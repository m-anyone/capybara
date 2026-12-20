package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/openwrt"
)

func limitPayload(body, value string) string {
	return strings.TrimSuffix(body, "}") + `,"limit":` + value + `}`
}

func TestWiFiLimit(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	const add = `{"radio":["radio0","radio1"],"ssid":" 书房 🙂 ","encryption":"none","internet":true}`
	const rates = `{"upload":1250,"download":10000000}`
	w := wifiRequest(h, c, "POST", limitPayload(add, rates), nil)
	var config openwrt.WiFiConfig
	limit := openwrt.WiFiLimit{Upload: 1250, Download: 10_000_000}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &config) != nil || len(config.Networks) != 1 ||
		config.Networks[0].Limit != limit || config.Networks[0].Secondary != "radio1" {
		t.Fatalf("unexpected open WiFi limit: HTTP %d, %+v", w.Code, config.Networks)
	}

	// 原值由整个热点的 revision 核对. 区分设置, 取消和保留限速.
	for _, tc := range []struct {
		access string
		want   *openwrt.WiFiLimit
	}{
		{limitPayload(wifiUpdateRights, rates), &limit},
		{limitPayload(wifiUpdateRights, `{"upload":0,"download":0}`), &openwrt.WiFiLimit{}},
		{wifiUpdateRights, nil},
	} {
		w := wifiRequest(h, c, "PATCH", dualWiFiBody(wifiUpdateStart+`{"access":`+tc.access+`}}`), nil)
		got := r.wifiUpdate.Access
		if w.Code != 200 || r.wifiRef.Revision != wifiVersion || r.wifiRef.Secondary != "radio1" ||
			got == nil || (got.Limit == nil) != (tc.want == nil) || tc.want != nil && *got.Limit != *tc.want {
			t.Fatalf("unexpected access update: HTTP %d, %+v", w.Code, got)
		}
	}
}

func TestWiFiLimitValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, value := range []string{
		`null`, `{}`, `[]`, `{"upload":0}`, `{"upload":0,"download":null}`, `{"upload":0,"download":-1}`,
		`{"upload":10000001,"download":1}`, `{"upload":1.5,"download":0}`, `{"upload":"1","download":0}`,
		`{"download":0,"upload":0,"upload":100}`, `{"upload":0,"download":0,"interface":"br-lan"}`,
	} {
		for method, body := range map[string]string{
			"POST":  limitPayload(wifiAdd, value),
			"PATCH": wifiUpdateStart + `{"access":` + limitPayload(wifiUpdateRights, value) + `}}`,
		} {
			w := wifiRequest(h, c, method, body, nil)
			if w.Code != 400 || r.writes != 0 {
				t.Fatalf("%s: accepted %s: HTTP %d, writes %d", method, value, w.Code, r.writes)
			}
		}
	}
}
