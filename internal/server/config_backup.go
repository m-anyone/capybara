package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"syscall"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const previewHeader = "X-Capybara-Preview"

type configPreview struct {
	Revision          string           `json:"revision"`
	Hostname          string           `json:"hostname"`
	Timezone          string           `json:"timezone"`
	Hosts             int              `json:"hosts"`
	DeviceNotes       int              `json:"deviceNotes"`
	SessionTTLSeconds int64            `json:"sessionTTLSeconds"`
	MaxSessions       int              `json:"maxSessions"`
	Port              int              `json:"port,omitempty"`
	RebootPlan        store.RebootPlan `json:"rebootPlan"`
}

type configSnapshot struct {
	backupConfig
	names openwrt.HostnameState
}

func (a *api) snapshot(ctx context.Context, zone string) (configSnapshot, error) {
	names, err := a.router.Hostname(ctx)
	if err != nil {
		return configSnapshot{}, err
	}
	hosts, err := a.router.Hosts(ctx)
	if err != nil {
		return configSnapshot{}, err
	}
	if hosts == nil {
		hosts = []openwrt.Host{}
	}
	app, err := a.db.ExportConfig(ctx)
	if err != nil {
		return configSnapshot{}, err
	}
	// 沿用 v1 文件格式, 将 OpenWrt 的实时计划写入原有字段.
	app.RebootPlan, _, err = a.readRebootPlan(ctx)
	if err != nil {
		return configSnapshot{}, err
	}
	// 导出使用 OpenWrt 启动时加载的名称. 导入回滚保留两处实际原值.
	return configSnapshot{
		backupConfig: backupConfig{
			Format: backupFormat, Version: backupVersion, Hostname: names.ConfiguredName(),
			Timezone: zone, Hosts: hosts, App: app,
		},
		names: names,
	}, nil
}

// 预览只绑定这次导入会替换的配置和文件内容. 运行名称与时区规则也可能由 LuCI 单独修改.
// 旧备份保留目标端口, 因此预览后仅改变端口仍能继续导入.
func (current configSnapshot) previewRevision(data []byte, zoneRevision string, replacePort bool) string {
	if !replacePort {
		current.App.Port = 0
	}
	return openwrt.Revision([]any{current.backupConfig, current.names, zoneRevision, sha256.Sum256(data)})
}

func (a *api) configBackup(w http.ResponseWriter, r *http.Request, data []byte) {
	ctx := r.Context()
	var next backupConfig
	var err error
	if r.Method != http.MethodGet {
		next, err = parseBackup(data)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	// 重试导入时先处理上次暂时无法回滚的步骤, 再重新读取快照.
	if r.Method == http.MethodPut {
		if values := r.Header.Values(previewHeader); len(values) != 1 || !openwrt.ValidRevision(values[0]) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// 同一次请求可能包含上次恢复, 新的导入和失败后的回滚.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(95 * time.Second))
		if a.recoverConfigImport(ctx) != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	zones, err := a.router.Timezones(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	if r.Method != http.MethodGet && next.Timezone != zones.Current && !slices.Contains(zones.Zones, next.Timezone) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	current, err := a.snapshot(ctx, zones.Current)
	if err != nil {
		failure(w, err)
		return
	}
	if r.Method == http.MethodGet {
		data, err := json.Marshal(current.backupConfig)
		if len(data) > maxBackupBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		// 导出前走一次相同的格式校验, 避免提供无法导入的文件.
		if _, invalid := parseBackup(data); err != nil || invalid != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		setConfigSize(w, len(data))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="capybara.json"`)
		_, _ = w.Write(data)
		return
	}

	// 预览和导入分别持有配置独占锁. 两次请求之间的编辑在恢复完成后重新核对.
	revision := current.previewRevision(data, zones.Revision, next.App.Port != 0)
	if r.Method == http.MethodPost {
		preview(w, configPreview{
			Revision: revision, Hostname: next.Hostname, Timezone: next.Timezone, Hosts: len(next.Hosts), DeviceNotes: len(next.App.DeviceNotes),
			SessionTTLSeconds: next.App.SessionTTLSeconds, MaxSessions: next.App.MaxSessions, RebootPlan: next.App.RebootPlan,
			Port: next.App.Port,
		})
		return
	}
	if revision != r.Header.Get(previewHeader) {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}

	// 显式 -listen 仅覆盖运行值. 导回相同的持久化设置时沿用该覆盖.
	port := next.App.Port
	if a.runtime.ChangePort == nil && port != 0 {
		if port != current.App.Port {
			w.WriteHeader(http.StatusLocked)
			return
		}
		port = 0
	}
	if port != 0 && port != a.runtime.Port() {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(150 * time.Second))
	}
	err = a.restoreConfig(ctx, current, next, w, port)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, errFixedPort), errors.Is(err, syscall.EADDRINUSE):
		w.WriteHeader(http.StatusLocked)
	case errors.Is(err, errRollback), errors.Is(err, openwrt.ErrCronRollback):
		w.WriteHeader(http.StatusInternalServerError)
	case errors.Is(err, openwrt.ErrHostConflict):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, openwrt.ErrImportConflict), errors.Is(err, openwrt.ErrCronConflict):
		w.WriteHeader(http.StatusPreconditionFailed)
	case errors.Is(err, openwrt.ErrInvalidTimezone):
		w.WriteHeader(http.StatusUnprocessableEntity)
	default:
		failure(w, err)
	}
}
