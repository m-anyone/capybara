package server

import (
	"encoding/json"
	"net/http"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

// 当期采样完成后立即响应, 每个历史周期分别提供可用状态.
func (a *api) deviceTraffic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	// 设备查询可能完成用户已确认的待重置操作.
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	query := r.URL.Query()
	mac := openwrt.DeviceMAC(query.Get("mac"))
	if mac == "" || len(query["mac"]) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	report, err := a.traffic.Report(r.Context(), a.router, mac)
	if err != nil {
		w.WriteHeader(trafficErrorStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(trafficResponse{report, a.archiveIssue(r.Context())})
}

type trafficResponse struct {
	traffic.Report
	ArchiveIssue *archiveIssue `json:"archiveIssue,omitempty"`
}
