package server

import (
	"net/http"

	"capybara/internal/openwrt"
)

func (a *api) deviceHostname(w http.ResponseWriter, r *http.Request) {
	req, ok := a.readDeviceLease(w, r, "hostname", openwrt.ValidDeviceHostname)
	if !ok {
		return
	}
	var state openwrt.DeviceHostnameState
	var err error
	if r.Method == http.MethodGet {
		state, err = a.router.DeviceHostname(r.Context(), req.mac)
	} else {
		state, err = a.router.SetDeviceHostname(r.Context(), req.mac, req.revision, req.value)
		a.deviceNameResult(err)
	}
	writeDeviceLease(w, state, err)
}
