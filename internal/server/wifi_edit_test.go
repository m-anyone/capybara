package server

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/openwrt"
)

func (r *wifiRouter) EditWiFi(_ context.Context, ref openwrt.WiFiRef, newSSID, password string) error {
	for i, n := range r.config.Networks {
		if n.ID == ref.ID && n.Radio == ref.Radio && n.SSID == ref.SSID {
			r.config.Networks[i].SSID = newSSID
			if password != "" {
				r.password = password
			}
			return nil
		}
	}
	return openwrt.ErrWiFiConflict
}

func TestWiFiEdit(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	network := openwrt.WiFiNetwork{
		ID: "default_radio0", Radio: "radio0", Secondary: "radio1", SSID: " 书房 🙂 ",
		Disabled: true, Gateway: "192.168.45.1", Encryption: "sae", Internet: true, Admin: true,
	}
	r.config.Networks = []openwrt.WiFiNetwork{network}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	const password = " example-456 "
	passwordOnly := strings.NewReplacer("楼上", "书房", "example-456", "example-789").Replace(wifiEdit)
	for _, tc := range []struct{ body, ssid, wantKey string }{
		{passwordOnly, " 书房 🙂 ", " example-789 "},
		{wifiEdit, " 楼上 🙂 ", password},
		{strings.TrimSuffix(strings.Replace(wifiRemove, "书房", "楼上", 1), "}") + `,"newSSID":"客厅"}`, "客厅", password},
	} {
		w := wifiRequest(h, c, "PATCH", tc.body, nil)
		network.SSID = tc.ssid
		var cfg openwrt.WiFiConfig
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || len(cfg.Networks) != 1 ||
			!reflect.DeepEqual(cfg.Networks[0], network) || r.password != tc.wantKey ||
			strings.Contains(w.Body.String(), "password") || strings.Contains(w.Body.String(), "example-") {
			t.Fatalf("invalid edit or public response: HTTP %d", w.Code)
		}
	}
	if got := wifiRequest(h, c, "PATCH", wifiEdit, nil); got.Code != 409 || got.Body.Len() != 0 {
		t.Fatalf("stale SSID: HTTP %d", got.Code)
	}
}

func TestWiFiEditValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(extra string) {
		t.Helper()
		body := strings.TrimSuffix(wifiRemove, "}") + "," + extra + "}"
		if got := wifiRequest(h, c, "PATCH", body, nil); got.Code != 400 || got.Body.Len() != 0 || r.writes != 0 {
			t.Fatalf("invalid edit: HTTP %d, writes %d", got.Code, r.writes)
		}
	}
	for _, invalid := range []string{`""`, `" "`, `null`, `[]`, `"\n"`, `"\ud800"`, `"` + strings.Repeat("猫", 11) + `"`, `"a","newSSID":"b"`} {
		check(`"newSSID":` + invalid)
	}
	for _, invalid := range []string{`""`, `null`, `12345678`, `"1234567"`, `"abcdefg密"`, `"12345678\n"`,
		`"` + strings.Repeat("a", 64) + `"`, `"12345678","password":"abcdefgh"`} {
		check(`"newSSID":"新名称","password":` + invalid)
	}
	for _, extra := range []string{`"password":"12345678"`, `"enabled":false,"password":"12345678"`, `"radios":["radio1"],"password":"12345678"`,
		`"newSSID":"新名称","enabled":true`, `"newSSID":"新名称","radios":[]`, `"newSSID":"新名称","radios":["radio1"]`, `"newSSID":"新名称","admin":true`} {
		check(extra)
	}
}
