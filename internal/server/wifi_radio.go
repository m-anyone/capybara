package server

import (
	"net/http"

	"capybara/internal/openwrt"
)

func (a *api) wifiRadio(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a.serveWiFi(w, r, a.writeWiFiRadio)
}

func (a *api) writeWiFiRadio(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	var input openwrt.WiFiRadioInput
	// 所有字段均为必填字符串. 空字符串表示沿用系统默认功率, 与 JSON null 分开处理.
	if !readObject(w, r, 1024, map[string]any{
		"id": (*wifiText)(&input.ID), "revision": (*wifiText)(&input.Revision),
		"channel": (*wifiText)(&input.Channel), "htmode": (*wifiText)(&input.HTMode),
		"txpower": (*wifiText)(&input.TXPower),
	}) {
		return false
	}
	if !openwrt.ValidWiFiRadioInput(input) {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	return a.wifiWriteOK(w, a.router.SetWiFiRadio(r.Context(), input))
}
