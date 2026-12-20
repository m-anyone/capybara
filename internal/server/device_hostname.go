package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"capybara/internal/openwrt"
)

func (a *api) deviceHostname(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var state openwrt.DeviceHostnameState
	var err error
	if r.Method == http.MethodGet {
		query, parseErr := url.ParseQuery(r.URL.RawQuery)
		mac := openwrt.DeviceMAC(query.Get("mac"))
		if parseErr != nil || len(query) != 1 || len(query["mac"]) != 1 || mac == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		state, err = a.router.DeviceHostname(r.Context(), mac)
	} else {
		// 只接受正文中的目标 MAC. 空字符串表示恢复自动识别, null 和缺失字段属于格式错误.
		var mac, revision string
		var hostname *string
		if !readObject(w, r, 1024, map[string]any{
			"mac": &mac, "hostname": &hostname, "revision": &revision,
		}) {
			return
		}
		mac = openwrt.DeviceMAC(mac)
		if r.URL.RawQuery != "" || mac == "" || !openwrt.ValidRevision(revision) ||
			hostname == nil || !openwrt.ValidDeviceHostname(*hostname) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(60 * time.Second))
		state, err = a.router.SetDeviceHostname(r.Context(), mac, revision, *hostname)
		a.deviceNameResult(err)
	}

	switch {
	case err == nil:
		writeJSON(w, state)
	case errors.Is(err, openwrt.ErrDeviceHostnameRecovery):
		w.WriteHeader(http.StatusFailedDependency)
	case errors.Is(err, openwrt.ErrHostnameChanged):
		// 直接返回写锁内核对的名称和版本, 供用户保留草稿后重新确认.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPreconditionFailed)
		_ = json.NewEncoder(w).Encode(state)
	case errors.Is(err, openwrt.ErrInvalidHostname):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, openwrt.ErrHostConflict):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, openwrt.ErrDeviceHostnameUnsupported):
		w.WriteHeader(http.StatusUnprocessableEntity)
	case errors.Is(err, openwrt.ErrHostsPending):
		w.WriteHeader(http.StatusLocked)
	default:
		failure(w, err)
	}
}
