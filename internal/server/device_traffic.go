package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

// 每次返回同一 MAC 的五档系统流量汇总, 浏览器可在两次读取之间切换展示范围.
func (a *api) deviceTraffic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	query := r.URL.Query()
	mac := openwrt.DeviceMAC(query.Get("mac"))
	if mac == "" || len(query["mac"]) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	report, err := a.traffic.Report(r.Context(), a.router, mac)
	switch {
	case errors.Is(err, openwrt.ErrNLBWMissing):
		w.WriteHeader(http.StatusFailedDependency)
		return
	case errors.Is(err, openwrt.ErrNLBWStopped):
		w.WriteHeader(http.StatusBadGateway)
		return
	case errors.Is(err, traffic.ErrNotDaily):
		w.WriteHeader(http.StatusConflict)
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(report)
}
