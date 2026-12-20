package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"capybara/internal/openwrt"
)

type deviceLeaseRequest struct {
	mac, revision, value string
}

// 同一条 DHCP 记录的主机名和固定 IP 分开提交, 每个接口只接受自己的字段和版本.
func (a *api) readDeviceLease(w http.ResponseWriter, r *http.Request, field string, valid func(string) bool) (deviceLeaseRequest, bool) {
	var req deviceLeaseRequest
	if !a.authorizeSetting(w, r) {
		return req, false
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return req, false
	}
	if r.Method == http.MethodGet {
		query, err := url.ParseQuery(r.URL.RawQuery)
		req.mac = openwrt.DeviceMAC(query.Get("mac"))
		if err != nil || len(query) != 1 || len(query["mac"]) != 1 || req.mac == "" {
			w.WriteHeader(http.StatusBadRequest)
			return req, false
		}
		return req, true
	}
	// 空字符串表示清除设置, 解析时保留 null 和缺失字段的区别.
	var value *string
	if !readObject(w, r, 1024, map[string]any{"mac": &req.mac, field: &value, "revision": &req.revision}) {
		return req, false
	}
	req.mac = openwrt.DeviceMAC(req.mac)
	if r.URL.RawQuery != "" || req.mac == "" || !openwrt.ValidRevision(req.revision) || value == nil || !valid(*value) {
		w.WriteHeader(http.StatusBadRequest)
		return req, false
	}
	req.value = *value
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(60 * time.Second))
	return req, true
}

func writeDeviceLease(w http.ResponseWriter, state any, err error) {
	switch {
	case err == nil:
		writeJSON(w, state)
	case errors.Is(err, openwrt.ErrDeviceHostnameRecovery), errors.Is(err, openwrt.ErrDeviceIPRecovery):
		w.WriteHeader(http.StatusFailedDependency)
	case errors.Is(err, openwrt.ErrHostnameChanged), errors.Is(err, openwrt.ErrDeviceIPChanged):
		// 将写锁内读取的最新配置和版本交给用户重新确认.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPreconditionFailed)
		_ = json.NewEncoder(w).Encode(state)
	case errors.Is(err, openwrt.ErrInvalidHostname), errors.Is(err, openwrt.ErrInvalidDeviceIP):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, openwrt.ErrHostConflict), errors.Is(err, openwrt.ErrDeviceIPConflict):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, openwrt.ErrDeviceIPSubnet):
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	case errors.Is(err, openwrt.ErrDeviceHostnameUnsupported), errors.Is(err, openwrt.ErrDeviceIPUnsupported):
		w.WriteHeader(http.StatusUnprocessableEntity)
	case errors.Is(err, openwrt.ErrHostsPending):
		w.WriteHeader(http.StatusLocked)
	default:
		failure(w, err)
	}
}
