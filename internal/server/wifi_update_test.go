package server

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

const (
	wifiUpdateStart  = wifiTarget + `,"update":`
	wifiUpdateRights = `{"internet":true,"lan":false,"admin":false,"expectedAccess":{"gateway":"192.168.45.1","internet":false,"lan":true,"admin":true}}`
	wifiUpdateBody   = wifiUpdateStart + `{"newSSID":" 楼上 \ud83d\ude42 ","password":" example-456 ","encryption":"sae","enabled":false,"radios":["radio1","radio0"],"access":` + wifiUpdateRights + `}}`
)

func (r *fakeRouter) UpdateWiFi(_ context.Context, ref openwrt.WiFiRef, update openwrt.WiFiUpdate) error {
	r.writes++
	r.wifiRef, r.wifiUpdate = ref, update
	return r.writeErr
}

func TestWiFiUpdate(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	ref := openwrt.WiFiRef{ID: "default_radio0", Radio: "radio0", SSID: " 书房 🙂 ", Revision: wifiVersion}
	enabled, disabled := true, false
	access := &openwrt.WiFiUpdateAccess{
		Internet:       true,
		ExpectedAccess: openwrt.WiFiAccessSnapshot{Gateway: "192.168.45.1", LAN: true, Admin: true},
	}
	for i, tc := range []struct {
		body string
		want openwrt.WiFiUpdate
	}{
		{wifiUpdateBody, openwrt.WiFiUpdate{
			NewSSID: " 楼上 🙂 ", Password: " example-456 ", Encryption: "sae", Enabled: &disabled,
			Radios: []string{"radio1", "radio0"}, Access: access,
		}},
		{wifiUpdateStart + `{"enabled":true}}`, openwrt.WiFiUpdate{Enabled: &enabled}},
		{wifiUpdateStart + `{"encryption":"sae-mixed"}}`, openwrt.WiFiUpdate{Encryption: "sae-mixed"}},
		{wifiUpdateStart + `{"password":" example-789 "}}`, openwrt.WiFiUpdate{Password: " example-789 "}},
		{wifiUpdateStart + `{"access":` + wifiUpdateRights + `}}`, openwrt.WiFiUpdate{Access: access}},
		{wifiUpdateStart + `{"access":{"internet":true,"lan":false,"admin":false,"expectedAccess":{"gateway":"","internet":false,"lan":false,"admin":false}}}}`,
			openwrt.WiFiUpdate{Access: &openwrt.WiFiUpdateAccess{Internet: true}}},
	} {
		w := wifiRequest(h, c, "PATCH", tc.body, nil)
		if w.Code != 200 || r.writes != i+1 || r.reads != i+1 || r.wifiRef != ref || !reflect.DeepEqual(r.wifiUpdate, tc.want) ||
			strings.TrimSpace(w.Body.String()) != `{"radios":[],"networks":[]}` {
			t.Fatalf("update %d: HTTP %d, writes %d, reads %d", i, w.Code, r.writes, r.reads)
		}
	}
	// 双频改为单频时, 原始网卡与目标网卡分别传入路由器.
	ref.Secondary = "radio1"
	w := wifiRequest(h, c, "PATCH", dualWiFiBody(wifiUpdateStart+`{"radios":["radio0"]}}`), nil)
	if w.Code != 200 || r.wifiRef != ref || !reflect.DeepEqual(r.wifiUpdate.Radios, []string{"radio0"}) {
		t.Fatalf("unexpected source or target radios: %+v, %v", r.wifiRef, r.wifiUpdate.Radios)
	}
}

func TestWiFiUpdateValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	check := func(raw string) {
		t.Helper()
		w := wifiRequest(h, c, "PATCH", wifiUpdateStart+raw+"}", nil)
		if w.Code != 400 || w.Body.Len() != 0 || r.reads != 0 || r.writes != 0 {
			t.Fatalf("invalid update %s: HTTP %d, reads %d, writes %d", raw, w.Code, r.reads, r.writes)
		}
	}
	for _, bad := range []string{
		`null`, `[]`, `{}`, `{"enabled":false},"update":{"enabled":true}`,
		`{"enabled":false,"\u0065nabled":true}`, `{"Enabled":true}`, `{"internet":true}`,
		`{"enabled":"false"}`, `{"enabled":null,"newSSID":"客厅"}`, `{"newSSID":"\ud800"}`, `{"newSSID":" "}`, `{"password":"short"}`,
		`{"encryption":"none"}`, `{"radios":"radio0"}`, `{"radios":["radio0","radio0"]}`,
		`{"access":{}}`, `{"access":{"internet":false,"lan":false,"admin":false}}`,
	} {
		check(bad)
	}
	for _, bad := range []string{
		`"newSSID":""`, `"password":""`, `"encryption":""`, `"radios":[]`,
		`"newSSID":null`, `"password":null`, `"encryption":null`, `"access":null`, `"radios":null`,
	} {
		check(`{"enabled":false,` + bad + `}`)
	}
	for _, extra := range []string{`"newSSID":"客厅"`, `"password":"12345678"`, `"enabled":true`, `"radios":["radio1"]`} {
		check(`{"enabled":false},` + extra)
	}
	for _, bad := range []string{
		strings.Replace(wifiUpdateRights, `"lan":false,`, "", 1),
		strings.Replace(wifiUpdateRights, `"lan":false`, `"lan":null`, 1),
		strings.Replace(wifiUpdateRights, `"lan":false`, `"lan":false,"lan":true`, 1),
		strings.Replace(wifiUpdateRights, `"admin":true`, `"admin":null`, 1),
		strings.Replace(wifiUpdateRights, `"admin":true`, `"admin":false,"admin":true`, 1),
		strings.Replace(wifiUpdateRights, "192.168.45.1", "invalid", 1),
		`{"internet":true,"lan":false,"admin":false,"expectedAccess":null}`,
	} {
		check(`{"access":` + bad + `}`)
	}
}
