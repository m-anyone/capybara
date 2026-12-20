package server

import (
	"errors"
	"net/http"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

func (a *api) trafficReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !allowWrite(w, r) {
		return
	}
	// 每次重置需显式确认, 目标设备由 JSON 中唯一的 MAC 指定.
	confirm := r.Header.Values("X-Capybara-Confirm")
	if !sameOrigin(r) || len(confirm) != 1 || confirm[0] != "reset-device-traffic" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	raw, ok := readField(w, r, "mac", 256)
	if !ok {
		return
	}
	mac := openwrt.DeviceMAC(raw)
	if mac == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// 从实时采样到持久化基准共用独占锁, 与并发重置、安装服务和系统配置迁移互斥.
	finish := a.beginActivity(exclusiveChange)
	if finish == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer finish()
	pending, err := a.traffic.Reset(r.Context(), a.router, mac)
	if err != nil {
		w.WriteHeader(trafficErrorStatus(err))
		return
	}
	if pending {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func trafficErrorStatus(err error) int {
	switch {
	case errors.Is(err, openwrt.ErrNLBWMismatch):
		return http.StatusPreconditionFailed
	case errors.Is(err, traffic.ErrResetCheckpoint):
		return http.StatusInsufficientStorage
	case errors.Is(err, traffic.ErrResetStorage):
		return http.StatusInternalServerError
	case errors.Is(err, traffic.ErrNotDaily):
		return http.StatusConflict
	case errors.Is(err, openwrt.ErrNLBWMissing):
		return http.StatusFailedDependency
	case errors.Is(err, openwrt.ErrNLBWStopped):
		return http.StatusBadGateway
	default:
		return http.StatusServiceUnavailable
	}
}
