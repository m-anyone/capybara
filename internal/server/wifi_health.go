package server

import (
	"errors"
	"net/http"

	"capybara/internal/openwrt"
)

// 健康检查仅由登录后的用户主动发起. 目标地址和检查项目由路由器确定.
func (a *api) wifiHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !allowWrite(w, r) || !a.authorized(w, r, sessionID(r)) {
		return
	}
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var target openwrt.WiFiHealthTarget
	if !readObject(w, r, 512, map[string]any{
		"id": (*wifiText)(&target.ID), "revision": (*wifiText)(&target.Revision),
	}) {
		return
	}
	if !target.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// 每次检查会读取内核防火墙并发起网络探测. 多个页面同时点击时限制资源占用.
	if !a.checkingWiFi.CompareAndSwap(false, true) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	defer a.checkingWiFi.Store(false)
	report, err := a.router.WiFiHealth(r.Context(), target)
	switch {
	case err == nil:
		writeJSON(w, report)
	case errors.Is(err, openwrt.ErrWiFiConflict):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, openwrt.ErrInvalidWiFi):
		w.WriteHeader(http.StatusBadRequest)
	default:
		failure(w, err)
	}
}
