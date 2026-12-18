package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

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
		// 速率单位为 Kbps. 显式 0 解除该方向的限制, 两项都为 0 时清除规则.
		var mac string
		var upload, download *int
		if !readObject(w, r, 1024, map[string]any{
			"mac": &mac, "upload": &upload, "download": &download,
		}) {
			return
		}
		if upload == nil || download == nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		limit := openwrt.DeviceLimit{MAC: openwrt.DeviceMAC(mac), Upload: *upload, Download: *download}
		if !openwrt.ValidDeviceLimit(limit) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// 为系统应用限速规则和失败时的回滚预留响应时间.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
		err = a.router.SetDeviceLimit(ctx, limit)
	}

	// 保存成功后读回系统限速规则和生效状态.
	if err == nil {
		config, err = a.router.DeviceLimits(ctx)
	}
	if err != nil {
		switch {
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
