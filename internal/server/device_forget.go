package server

import (
	"errors"
	"net/http"
	"time"

	"capybara/internal/openwrt"
)

// 常规设备编辑沿用各自的锁. 清理独占编辑锁, 保证从核对历史和配置到移除别名期间与各项提交互斥.
func (a *api) deviceSetting(next http.HandlerFunc) http.HandlerFunc {
	return a.setting(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			a.history.edits.RLock()
			defer a.history.edits.RUnlock()
		}
		next(w, r)
	})
}

func (a *api) forgetDevice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorizeUpdate(w, r) {
		return
	}
	var mac, revision string
	if !readObject(w, r, 256, map[string]any{"mac": &mac, "revision": &revision}) {
		return
	}
	mac = openwrt.DeviceMAC(mac)
	if mac == "" || !openwrt.ValidRevision(revision) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(120 * time.Second))
	err := a.confirmDeviceCleanup(r.Context(), mac, revision)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, errDeviceChanged):
		w.WriteHeader(http.StatusPreconditionFailed)
	case errors.Is(err, errDeviceConfig):
		w.WriteHeader(http.StatusUnprocessableEntity)
	case errors.Is(err, errCleanupPending):
		w.WriteHeader(http.StatusFailedDependency)
	default:
		failure(w, err)
	}
}
