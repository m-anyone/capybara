package server

import (
	"context"
	"errors"
	"net/http"

	"capybara/internal/backup"
	"capybara/internal/openwrt"
)

func (a *api) openwrtBackup(w http.ResponseWriter, r *http.Request, data []byte) {
	ctx := r.Context()
	identity, err := a.router.FirmwareIdentity(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	files, err := a.router.BackupFiles(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	exporting := r.Method == http.MethodGet
	if !exporting {
		// 新设备可能尚未生成限速和管理访问文件. 归档校验会按路径核对受管脚本和规则.
		files = append(files, openwrt.LimitConfigPath, openwrt.LimitKeepPath, openwrt.LimitHookPath)
		files = append(files, openwrt.AccessAssetPaths...)
	}
	if exporting {
		data, err = a.router.BackupOpenWrt(ctx)
		if err != nil {
			failure(w, err)
			return
		}
	}
	// 预览和实际恢复都以当前系统的清单为准. 只把重新打包的普通文件传给 sysupgrade.
	archive, summary, err := backup.Prepare(data, files, identity, exporting)
	if err != nil {
		switch {
		case errors.Is(err, backup.ErrTooLarge):
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		case exporting:
			failure(w, err)
		case errors.Is(err, backup.ErrIncompatible):
			w.WriteHeader(http.StatusConflict)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
		download(w, "openwrt.tar.gz", "application/gzip", archive)
	case http.MethodPost:
		preview(w, summary)
	case http.MethodPut:
		if ctx.Err() != nil {
			failure(w, ctx.Err())
			return
		}
		// 写入摘要确认过的配置后由用户选择重启时机. 浏览器断开时保留命令自身的超时.
		if err := a.router.RestoreOpenWrt(context.WithoutCancel(ctx), archive); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		a.traffic.Invalidate()
		w.WriteHeader(http.StatusNoContent)
	}
}
