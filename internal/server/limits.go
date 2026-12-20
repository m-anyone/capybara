package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

func (a *api) deviceLimits(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	ctx := r.Context()
	var config openwrt.LimitConfig
	var err error
	if r.Method == http.MethodPut {
		// 原值和目标值共用一个 MAC. 两项均为 0 表示该设备无限速, 缺失或 null 属于格式错误.
		var mac string
		var snapshot json.RawMessage
		var upload, download, oldUpload, oldDownload *int
		if !readObject(w, r, 1024, map[string]any{
			"mac": &mac, "upload": &upload, "download": &download, "expected": &snapshot,
		}) {
			return
		}
		if !decodeFields(json.NewDecoder(bytes.NewReader(snapshot)), map[string]any{
			"upload": &oldUpload, "download": &oldDownload,
		}) || upload == nil || download == nil || oldUpload == nil || oldDownload == nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mac = openwrt.DeviceMAC(mac)
		expected := openwrt.DeviceLimit{MAC: mac, Upload: *oldUpload, Download: *oldDownload}
		next := openwrt.DeviceLimit{MAC: mac, Upload: *upload, Download: *download}
		if !openwrt.ValidDeviceLimit(expected) || !openwrt.ValidDeviceLimit(next) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// 为系统应用限速规则和失败时的回滚预留响应时间.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(60 * time.Second))
		err = a.router.SetDeviceLimit(ctx, expected, next)
	}

	// 保存成功后读回系统限速规则和生效状态.
	if err == nil {
		config, err = a.router.DeviceLimits(ctx)
		// 保存后到回读之间也可能发生接口切换. 运行规则尚未匹配时交给后台核对.
		if r.Method == http.MethodPut && (err != nil || !config.Active) {
			err = openwrt.ErrLimitPending
		}
	}
	if err != nil {
		switch {
		case r.Method == http.MethodPut && errors.Is(err, openwrt.ErrLimitChanged):
			w.WriteHeader(http.StatusPreconditionFailed)
		case r.Method == http.MethodPut && errors.Is(err, openwrt.ErrLimitPending):
			a.recordLimitFailure(ctx, err)
			a.scheduleRetry(&a.limitRetries, a.refreshDeviceLimits)
			w.WriteHeader(http.StatusConflict)
		case errors.Is(err, openwrt.ErrInvalidLimit):
			w.WriteHeader(http.StatusBadRequest)
		case errors.Is(err, openwrt.ErrLimitUnavailable):
			w.WriteHeader(http.StatusFailedDependency)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}
	if config.Limits == nil {
		config.Limits = []openwrt.DeviceLimit{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(config)
}

// 启动和重试都按系统现有规则同步, 同一轮故障只记录首次失败和最终恢复.
func (a *api) refreshDeviceLimits(ctx context.Context) bool {
	pending := a.limitPending.Load()
	if err := a.router.RefreshDeviceLimits(ctx); err != nil {
		if ctx.Err() != context.Canceled {
			a.recordLimitFailure(ctx, err)
		}
		return true
	}
	// 核对期间若又有新提交待确认, 由下一轮核对记录恢复结果.
	if pending != 0 && a.limitPending.CompareAndSwap(pending, 0) {
		diagnostics.Info(ctx, "devices.refresh", "recovered")
	}
	return false
}

func (a *api) recordLimitFailure(ctx context.Context, err error) {
	if a.limitPending.Add(1) != 1 {
		return
	}
	reason := "unavailable"
	if errors.Is(err, openwrt.ErrLimitPending) {
		reason = "config_changed"
	}
	diagnostics.Error(ctx, "devices.refresh", "failed", diagnostics.Reason(reason))
}
