package server

import (
	"net/http"

	"capybara/internal/openwrt"
)

func (a *api) devices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	devices, err := a.router.Devices(r.Context())
	if err != nil {
		failure(w, err)
		return
	}

	// 列表和地址始终使用数组, 包括刚接入还未获得地址的设备.
	if devices == nil {
		devices = []openwrt.Device{}
	}
	for i := range devices {
		if devices[i].Addresses == nil {
			devices[i].Addresses = []string{}
		}
	}
	writeJSON(w, struct {
		Devices []openwrt.Device `json:"devices"`
	}{devices})
}
