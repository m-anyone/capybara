package server

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/openwrt"
)

// 反序提交原始网卡, 同时保留请求中的目标频段.
func dualWiFiBody(body string) string {
	return strings.Replace(body, `"expectedRadios":["radio0"]`, `"expectedRadios":["radio1","radio0"]`, 1)
}

func (r *wifiRouter) UpdateWiFi(ctx context.Context, ref openwrt.WiFiRef, update openwrt.WiFiUpdate) error {
	n := r.target(ref)
	if n == nil {
		return openwrt.ErrWiFiConflict
	}
	if update.Enabled != nil {
		n.Disabled = !*update.Enabled
	}
	return r.fakeRouter.UpdateWiFi(ctx, ref, update)
}

func TestWiFiBandSnapshot(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(method, body string, status int) {
		t.Helper()
		got := wifiRequest(h, c, method, body, nil)
		if got.Code != status || (status == 409 && got.Body.Len() != 0) {
			t.Fatalf("%s: HTTP %d, want %d", method, got.Code, status)
		}
	}
	check("POST", wifiAdd, 200)
	check("PATCH", wifiBands, 200)
	// 另一端已扩展双频. 旧单频请求和副网卡不符的请求都应保留当前配置.
	before := r.config.Networks[0]
	for _, req := range wifiRequests {
		if req.method == "GET" || req.method == "POST" {
			continue
		}
		check(req.method, req.body, 409)
		check(req.method, strings.Replace(req.body, `["radio0"]`, `["radio0","radio2"]`, 1), 409)
		if !reflect.DeepEqual(r.config.Networks, []openwrt.WiFiNetwork{before}) || r.password != "" || r.writes != 0 {
			t.Fatalf("%s: stale snapshot changed the network", req.method)
		}
	}

	// 编辑弹窗只改启停时, 请求中只有原网卡, 目标频段沿用路由器配置.
	const disable = wifiUpdateStart + `{"enabled":false}}`
	check("PATCH", disable, 409)
	if r.config.Networks[0].Disabled {
		t.Fatal("stale single-band request disabled the dual-band WiFi")
	}
	check("PATCH", dualWiFiBody(disable), 200)
	check("PUT", dualWiFiBody(wifiToggle), 200)
	if n := r.config.Networks[0]; !n.Disabled || !n.Internet || n.Secondary != "radio1" {
		t.Fatalf("unexpected settings after retry: %+v", n)
	}
	check("DELETE", dualWiFiBody(wifiRemove), 200)
	if len(r.config.Networks) != 0 {
		t.Fatal("confirmed dual-band WiFi still present")
	}
}

func TestWiFiBandSnapshotValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	for _, req := range wifiRequests {
		if req.method == "GET" || req.method == "POST" {
			continue
		}
		check := func(body string) {
			t.Helper()
			if got := wifiRequest(h, c, req.method, body, nil); got.Code != 400 || r.reads != 0 || r.writes != 0 {
				t.Fatalf("%s: HTTP %d, reads %d, writes %d", req.method, got.Code, r.reads, r.writes)
			}
		}
		check(strings.Replace(req.body, `,"expectedRadios":["radio0"]`, "", 1))
		check(strings.Replace(req.body, `,"revision":"`+wifiVersion+`"`, "", 1))
		check(strings.Replace(req.body, wifiVersion, "old", 1))
		for _, invalid := range []string{
			`null`, `1`, `{}`, `"radio0"`, `[]`, `[""]`, `[null]`, `["radio0",null]`, `["radio0",""]`,
			`["radio1"]`, `["radio1","radio2"]`, `["radio0","radio0"]`, `["radio0","radio1","radio2"]`,
			`["radio0","invalid-id"]`, `["radio0",["nested"]]`, `["radio0"],"expectedRadios":["radio0"]`,
		} {
			check(strings.Replace(req.body, `["radio0"]`, invalid, 1))
		}
	}
}
