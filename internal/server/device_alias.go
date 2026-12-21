package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func (a *api) deviceAlias(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorizeSetting(w, r) {
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var mac string
	var value, expected wifiText
	if !readObject(w, r, 2048, map[string]any{"mac": &mac, "alias": &value, "expectedAlias": &expected}) {
		return
	}
	mac = openwrt.DeviceMAC(mac)
	// 仅裁剪首尾空格, 控制字符和换行交给单行校验拒绝. 原值按列表返回的规范形式精确核对.
	alias := strings.TrimFunc(string(value), func(r rune) bool { return unicode.Is(unicode.Zs, r) || r == '\uFEFF' })
	if r.URL.RawQuery != "" || mac == "" || !store.ValidDeviceAlias(alias) || !store.ValidDeviceAlias(string(expected)) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if expected == "" && alias != "" {
		known, err := a.knownDevice(ctx, mac)
		if err != nil {
			failure(w, err)
			return
		}
		if !known {
			w.WriteHeader(http.StatusNotFound)
			return
		}
	}
	current, err := a.db.SetDeviceAlias(ctx, mac, string(expected), alias)
	status := http.StatusOK
	switch {
	case errors.Is(err, store.ErrDeviceAliasChanged):
		status = http.StatusPreconditionFailed
	case errors.Is(err, store.ErrDeviceAliasPending):
		w.WriteHeader(http.StatusFailedDependency)
		return
	case err != nil:
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		MAC   string `json:"mac"`
		Alias string `json:"alias"`
	}{mac, current})
}

// 首次设置时核对目标仍在设备列表中, 防止旧弹窗恢复已忘记的设备.
// deviceSetting 持有编辑读锁. 仅在缺少本地记录时查询在线设备和系统配置.
func (a *api) knownDevice(ctx context.Context, mac string) (bool, error) {
	if known, err := a.db.HasDeviceRecord(ctx, mac); known || err != nil {
		return known, err
	}
	a.history.mu.Lock()
	defer a.history.mu.Unlock()
	views, _, err := a.deviceViews(ctx, false)
	_, found := views[mac]
	return found, err
}
