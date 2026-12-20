package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"capybara/internal/openwrt"
)

func (a *api) deviceBlocks(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	var devices []openwrt.DeviceBlock
	var err error
	if r.Method == http.MethodGet {
		devices, err = a.router.DeviceBlocks(ctx)
	} else {
		var device openwrt.DeviceBlock
		var expected, blocked *bool
		var note, before *wifiText
		if !readObject(w, r, 1024, map[string]any{
			"mac": &device.MAC, "expectedBlocked": &expected, "blocked": &blocked,
			"note": &optionalField{&note}, "expectedNote": &optionalField{&before},
		}) {
			return
		}
		device.MAC = openwrt.DeviceMAC(device.MAC)
		if device.MAC == "" || expected == nil || blocked == nil || *expected == *blocked {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !*blocked {
			setAction(w, "devices.unblock")
		}
		var ok bool
		device.Note, ok = deviceBlockNote(*blocked, note, before)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90 * time.Second))
		devices, err = a.router.SetDeviceBlocked(ctx, device, *expected, *blocked)
		a.trackWiFiRecovery(err)
	}

	status := http.StatusOK
	switch {
	case errors.Is(err, openwrt.ErrDeviceBlockUnsupported):
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	case r.Method == http.MethodPut && errors.Is(err, openwrt.ErrDeviceBlockChanged):
		// 冲突时返回写锁内核对的最新名单, 供用户重新确认.
		status = http.StatusPreconditionFailed
	default:
		if !wifiResultOK(w, err) {
			return
		}
	}

	if devices == nil {
		devices = []openwrt.DeviceBlock{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Devices []openwrt.DeviceBlock `json:"devices"`
	}{devices})
}

// 拉黑时提交新备注, 取消时核对弹窗中的原备注. 省略字段表示空备注.
func deviceBlockNote(blocked bool, note, before *wifiText) (string, bool) {
	if !blocked {
		note, before = before, note
	}
	if before != nil {
		return "", false
	}
	if note == nil {
		return "", true
	}
	value := string(*note)
	if !openwrt.ValidDeviceBlockNote(value) {
		return "", false
	}
	return strings.TrimSpace(value), true
}
