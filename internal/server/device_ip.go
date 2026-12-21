package server

import (
	"errors"
	"net/http"

	"capybara/internal/openwrt"
)

func (a *api) deviceIP(w http.ResponseWriter, r *http.Request) {
	req, ok := a.readDeviceLease(w, r, "ip", openwrt.ValidDeviceIP)
	if !ok {
		return
	}
	var state openwrt.DeviceIPState
	var err error
	if r.Method == http.MethodGet {
		state, err = a.router.DeviceIP(r.Context(), req.mac)
	} else {
		state, err = a.router.SetDeviceIP(r.Context(), req.mac, req.revision, req.value)
		// 保存时会先恢复上次写入, 调度器重新核对已暂停的任务.
		if errors.Is(err, openwrt.ErrDeviceIPRecovery) || a.deviceIPBlocked.Load() {
			a.scheduleRecovery(recoverDeviceIP)
		}
	}
	if state.Subnets == nil {
		state.Subnets = []openwrt.DeviceIPSubnet{}
	}
	writeDeviceLease(w, state, err)
}
