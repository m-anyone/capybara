package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/openwrt"
)

const (
	wifiPath    = "/api/session/wifi"
	wifiAdd     = `{"radio":"radio0","ssid":" 书房 \ud83d\ude42 ","encryption":"sae-mixed","password":" example-123 ","internet":false}`
	wifiToggle  = `{"id":"default_radio0","radio":"radio0","ssid":" 书房 🙂 ","internet":true}`
	wifiBands   = `{"id":"default_radio0","radio":"radio0","ssid":" 书房 🙂 ","radios":["radio0","radio1"]}`
	wifiEdit    = `{"id":"default_radio0","radio":"radio0","ssid":" 书房 🙂 ","newSSID":" 楼上 \ud83d\ude42 ","password":" example-456 "}`
	wifiDisable = `{"id":"default_radio0","radio":"radio0","ssid":" 书房 🙂 ","enabled":false}`
	wifiTarget  = `{"id":"default_radio0","radio":"radio0","ssid":" 书房 🙂 "}`
	wifiRemove  = `{"id":"default_radio0","radio":"radio0","ssid":" 书房 🙂 ","expectedRadios":["radio0"]}`
)

var wifiRequests = []struct{ method, body string }{
	{"GET", ""}, {"POST", wifiAdd}, {"PUT", wifiToggle},
	{"PATCH", wifiEdit}, {"PATCH", wifiBands}, {"PATCH", wifiDisable}, {"PATCH", wifiUpdateBody}, {"DELETE", wifiRemove},
}

func (r *fakeRouter) WiFi(context.Context) (openwrt.WiFiConfig, error) {
	r.reads++
	return openwrt.WiFiConfig{}, r.failure
}

func (r *fakeRouter) AddWiFi(context.Context, openwrt.WiFiInput) error {
	r.writes++
	return r.writeErr
}

func (r *fakeRouter) EditWiFi(context.Context, openwrt.WiFiRef, string, string) error {
	r.writes++
	return r.writeErr
}

func (r *fakeRouter) SetWiFiAccess(context.Context, openwrt.WiFiRef, bool, *bool, *bool, *openwrt.WiFiAccessSnapshot) error {
	r.writes++
	return r.writeErr
}

func (r *fakeRouter) SetWiFiBands(context.Context, openwrt.WiFiRef, []string) error {
	r.writes++
	return r.writeErr
}

func (r *fakeRouter) SetWiFiEnabled(context.Context, openwrt.WiFiRef, bool) error {
	r.writes++
	return r.writeErr
}

func (r *fakeRouter) DeleteWiFi(context.Context, openwrt.WiFiRef, []string) error {
	r.writes++
	return r.writeErr
}

func wifiRequest(h http.Handler, c *http.Cookie, method, body string, edit func(http.Header)) *httptest.ResponseRecorder {
	return settingRequest(h, c, wifiPath, method, body, func(header http.Header) {
		if method != "GET" {
			header.Set("Origin", "http://example.com")
			header.Set("Content-Type", "application/json; charset=utf-8")
			header.Set("X-Capybara-Request", "1")
		}
		if edit != nil {
			edit(header)
		}
	})
}

func TestWiFiAuthorization(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	for _, req := range wifiRequests {
		method, body := req.method, req.body
		if got := wifiRequest(h, nil, method, body, nil); got.Code != 401 {
			t.Errorf("%s unauthorized: %d", method, got.Code)
		}
		if got := wifiRequest(h, c, method, body, func(header http.Header) { header.Set("Origin", "http://elsewhere.invalid") }); got.Code != 403 {
			t.Errorf("%s origin: %d", method, got.Code)
		}
		if method == "GET" {
			continue
		}
		if got := wifiRequest(h, c, method, body, func(header http.Header) { header.Del("X-Capybara-Request") }); got.Code != 403 {
			t.Errorf("%s marker: %d", method, got.Code)
		}
		if got := wifiRequest(h, c, method, body, func(header http.Header) { header.Set("Content-Type", "text/plain") }); got.Code != 415 {
			t.Errorf("%s media type: %d", method, got.Code)
		}
		// 正在导入或导出系统配置时, 写入请求统一返回服务忙.
		api := h.(*api)
		api.migration.Lock()
		got := wifiRequest(h, c, method, body, nil)
		api.migration.Unlock()
		if got.Code != 503 {
			t.Errorf("%s migration: %d", method, got.Code)
		}
	}
	if got := wifiRequest(h, c, "HEAD", "", nil); got.Code != 405 || got.Header().Get("Allow") != "GET, POST, PUT, PATCH, DELETE" {
		t.Fatalf("method: %d", got.Code)
	}
	r.version[0]++
	if got := wifiRequest(h, c, "DELETE", wifiRemove, nil); got.Code != 401 {
		t.Fatalf("expired: %d", got.Code)
	}
	if r.reads != 0 || r.writes != 0 {
		t.Fatalf("unexpected reads=%d writes=%d", r.reads, r.writes)
	}
}

type wifiRouter struct {
	*fakeRouter
	config   openwrt.WiFiConfig
	password string
}

func (r *wifiRouter) WiFi(context.Context) (openwrt.WiFiConfig, error) { return r.config, nil }

func (r *wifiRouter) AddWiFi(_ context.Context, in openwrt.WiFiInput) error {
	if in.Radio != "radio0" || in.SSID != " 书房 🙂 " || in.Encryption != "sae-mixed" || in.Password != " example-123 " {
		return openwrt.ErrInvalidWiFi
	}
	r.config.Networks = []openwrt.WiFiNetwork{{
		ID: "default_radio0", Radio: in.Radio, SSID: in.SSID, Encryption: in.Encryption, Disabled: in.Disabled,
		Internet: in.Internet, LAN: in.LAN, Admin: in.Admin, CanToggle: true, Secondary: in.Secondary, CanChangeBands: true,
	}}
	return nil
}

func (r *wifiRouter) SetWiFiAccess(_ context.Context, ref openwrt.WiFiRef, internet bool, lan, admin *bool, expected *openwrt.WiFiAccessSnapshot) error {
	if ref.ID != "default_radio0" || ref.Radio != "radio0" || ref.SSID != " 书房 🙂 " || len(r.config.Networks) != 1 {
		return openwrt.ErrWiFiConflict
	}
	n := r.config.Networks[0]
	if expected != nil && *expected != (openwrt.WiFiAccessSnapshot{Gateway: n.Gateway, Internet: n.Internet, LAN: n.LAN, Admin: n.Admin}) {
		return openwrt.ErrWiFiConflict
	}
	r.config.Networks[0].Internet = internet
	r.config.Networks[0].Gateway = "192.168.45.1"
	if lan != nil {
		r.config.Networks[0].LAN = *lan
	}
	if admin != nil {
		r.config.Networks[0].Admin = *admin
	}
	return nil
}

func (r *wifiRouter) SetWiFiBands(_ context.Context, ref openwrt.WiFiRef, radios []string) error {
	if len(r.config.Networks) != 1 {
		return openwrt.ErrWiFiConflict
	}
	n := &r.config.Networks[0]
	if ref.ID != n.ID || ref.SSID != n.SSID || ref.Radio != n.Radio {
		return openwrt.ErrWiFiConflict
	}
	n.Radio, n.Secondary = radios[0], ""
	if len(radios) == 2 {
		n.Secondary = radios[1]
	}
	return nil
}

func (r *wifiRouter) DeleteWiFi(_ context.Context, ref openwrt.WiFiRef, expectedRadios []string) error {
	if len(r.config.Networks) != 1 {
		return openwrt.ErrWiFiConflict
	}
	n := r.config.Networks[0]
	if ref.ID != n.ID || ref.Radio != n.Radio || ref.SSID != n.SSID ||
		(n.Secondary == "" && len(expectedRadios) != 1) || (n.Secondary != "" && !slices.Contains(expectedRadios, n.Secondary)) {
		return openwrt.ErrWiFiConflict
	}
	r.config.Networks = nil
	return nil
}

func (r *wifiRouter) SetWiFiEnabled(_ context.Context, ref openwrt.WiFiRef, enabled bool) error {
	for i, n := range r.config.Networks {
		if n.ID == ref.ID && n.Radio == ref.Radio && n.SSID == ref.SSID {
			r.config.Networks[i].Disabled = !enabled
			return nil
		}
	}
	return openwrt.ErrWiFiConflict
}

func TestWiFiLifecycle(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if got := wifiRequest(h, c, "GET", "", nil); got.Code != 200 || strings.TrimSpace(got.Body.String()) != `{"radios":[],"networks":[]}` {
		t.Fatal(got.Body)
	}
	r.config.Radios = []openwrt.WiFiRadio{{ID: "radio0", Band: "5g"}}
	for _, tc := range []struct {
		method, body string
		count        int
		internet     bool
	}{
		{"POST", wifiAdd, 1, false}, {"PUT", wifiToggle, 1, true}, {"GET", "", 1, true},
		{"PUT", strings.Replace(wifiToggle, "true", "false", 1), 1, false}, {"DELETE", wifiRemove, 0, false},
		{"POST", strings.Replace(wifiAdd, "false", "true", 1), 1, true},
	} {
		got := wifiRequest(h, c, tc.method, tc.body, nil)
		var config openwrt.WiFiConfig
		if got.Code != 200 || got.Header().Get("Content-Type") != "application/json" || json.Unmarshal(got.Body.Bytes(), &config) != nil ||
			len(config.Radios) != 1 || config.Networks == nil || len(config.Networks) != tc.count ||
			strings.Contains(got.Body.String(), "password") || strings.Contains(got.Body.String(), "example-123") {
			t.Fatalf("%s: invalid public response, HTTP %d", tc.method, got.Code)
		}
		if tc.count != 0 && (!reflect.DeepEqual(config.Networks[0], r.config.Networks[0]) || config.Networks[0].Internet != tc.internet ||
			!config.Networks[0].CanToggle || !strings.Contains(got.Body.String(), `"internet":`)) {
			t.Fatal("network mismatch")
		}
	}
}

func TestWiFiLANAndAdminAccess(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	withAccess := func(body, fields string) string { return strings.TrimSuffix(body, "}") + "," + fields + "}" }
	for _, tc := range []struct {
		method, body string
		lan, admin   bool
		gateway      string
	}{
		{"POST", wifiAdd, false, false, ""},
		{"PUT", withAccess(wifiToggle, `"lan":true`), true, false, "192.168.45.1"},
		{"PUT", withAccess(wifiToggle, `"admin":true`), true, true, "192.168.45.1"},
		{"PUT", wifiToggle, true, true, "192.168.45.1"},
		{"PUT", withAccess(wifiToggle, `"lan":false`), false, true, "192.168.45.1"},
		{"PUT", withAccess(wifiToggle, `"lan":true,"admin":false`), true, false, "192.168.45.1"},
		{"POST", withAccess(wifiAdd, `"lan":true`), true, false, ""},
		{"POST", withAccess(wifiAdd, `"admin":true`), false, true, ""},
		{"GET", "", false, true, ""},
	} {
		w := wifiRequest(h, c, tc.method, tc.body, nil)
		var cfg openwrt.WiFiConfig
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || len(cfg.Networks) != 1 ||
			cfg.Networks[0].LAN != tc.lan || cfg.Networks[0].Admin != tc.admin || cfg.Networks[0].Gateway != tc.gateway ||
			!strings.Contains(w.Body.String(), `"lan":`) || !strings.Contains(w.Body.String(), `"admin":`) {
			t.Fatalf("%s: HTTP %d, want lan=%t admin=%t, got %+v", tc.method, w.Code, tc.lan, tc.admin, cfg.Networks)
		}
	}
}

func TestWiFiBands(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	r.config.Radios = []openwrt.WiFiRadio{{ID: "radio0", Band: "2g"}, {ID: "radio1", Band: "5g"}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	const dual = `["radio0","radio1"]`
	for _, tc := range []struct{ method, body, radio, secondary string }{
		{"POST", strings.Replace(wifiAdd, `"radio0"`, `["radio0"]`, 1), "radio0", ""},
		{"PATCH", wifiBands, "radio0", "radio1"},
		{"GET", "", "radio0", "radio1"},
		{"PATCH", strings.Replace(wifiBands, dual, `["radio1"]`, 1), "radio1", ""},
		{"POST", strings.Replace(wifiAdd, `"radio0"`, dual, 1), "radio0", "radio1"},
	} {
		w := wifiRequest(h, c, tc.method, tc.body, nil)
		var cfg openwrt.WiFiConfig
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || len(cfg.Networks) != 1 {
			t.Fatalf("%s: %d", tc.method, w.Code)
		}
		n := cfg.Networks[0]
		if n.Radio != tc.radio || n.Secondary != tc.secondary || !n.CanChangeBands ||
			strings.Contains(w.Body.String(), `"secondary":`) != (tc.secondary != "") || strings.Contains(w.Body.String(), "password") {
			t.Fatalf("unexpected bands for %s: %v", tc.method, n)
		}
	}
}

func TestWiFiDeleteSnapshot(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		method, body string
		status       int
	}{
		{"POST", wifiAdd, 200},
		{"PATCH", wifiBands, 200},
		{"DELETE", wifiRemove, 409},
		{"DELETE", strings.Replace(wifiRemove, `["radio0"]`, `["radio0","radio2"]`, 1), 409},
		{"DELETE", strings.Replace(wifiRemove, `["radio0"]`, `["radio1","radio0"]`, 1), 200},
	} {
		got := wifiRequest(h, c, tc.method, tc.body, nil)
		if got.Code != tc.status {
			t.Fatalf("%s: HTTP %d, want %d", tc.method, got.Code, tc.status)
		}
	}
	if len(r.config.Networks) != 0 {
		t.Fatal("confirmed dual-band WiFi still present")
	}
}

func TestWiFiEnabled(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	dual := strings.Replace(wifiAdd, `"radio0"`, `["radio0","radio1"]`, 1)
	add := strings.TrimSuffix(dual, "}") + `,"enabled":`
	for _, tc := range []struct {
		method, body string
		disabled     bool
	}{
		{"POST", dual, false},
		{"POST", add + "true}", false},
		{"POST", add + "false}", true},
		{"GET", "", true},
		{"PATCH", strings.Replace(wifiDisable, "false", "true", 1), false},
		{"PATCH", wifiDisable, true},
		{"PATCH", wifiDisable, true},
		{"GET", "", true},
	} {
		w := wifiRequest(h, c, tc.method, tc.body, nil)
		var cfg openwrt.WiFiConfig
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || len(cfg.Networks) != 1 {
			t.Fatalf("%s: HTTP %d", tc.method, w.Code)
		}
		n := cfg.Networks[0]
		if n.Disabled != tc.disabled || n.Radio != "radio0" || n.Secondary != "radio1" ||
			!strings.Contains(w.Body.String(), `"disabled":`) || strings.Contains(w.Body.String(), "password") {
			t.Fatalf("%s: unexpected network: %+v", tc.method, n)
		}
	}
	if got := wifiRequest(h, c, "PATCH", strings.Replace(wifiDisable, "书房", "客厅", 1), nil); got.Code != 409 {
		t.Fatalf("stale SSID: HTTP %d", got.Code)
	}
}

func TestWiFiValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(method, body string) {
		t.Helper()
		if got := wifiRequest(h, c, method, body, nil); got.Code != 400 || r.writes != 0 {
			t.Fatalf("%s: HTTP %d, writes %d", method, got.Code, r.writes)
		}
	}
	for _, req := range wifiRequests[1:] {
		method, body := req.method, req.body
		for _, bad := range []string{
			"null", "{}", "[]", body + "{}", body + strings.Repeat(" ", 2048),
			strings.Replace(body, `"ssid"`, `"SSID"`, 1),
			strings.Replace(body, `"ssid"`, `"ssid":"other","\u0073sid"`, 1),
			strings.Replace(body, "radio0", "radio0;bad", -1),
			strings.Replace(body, "书房", `\ud800`, 1),
			strings.Replace(body, "书房", "\xff", 1),
			strings.Replace(body, "书房", strings.Repeat("猫", 11), 1),
			strings.Replace(body, "书房", `\n`, 1),
			strings.Replace(body, `"radio"`, `"unexpected":1,"radio"`, 1),
		} {
			check(method, bad)
		}
	}
	for method, body := range map[string]string{"POST": wifiAdd, "PUT": wifiToggle} {
		for _, field := range []string{`,"lan":`, `,"admin":`} {
			for _, value := range []string{"null", `"false"`, "1", "false" + field + "true"} {
				check(method, strings.TrimSuffix(body, "}")+field+value+"}")
			}
		}
		for _, value := range []string{"", `,"internet":null`, `,"internet":0`, `,"internet":"false"`, `,"internet":false,"internet":true`} {
			check(method, body[:strings.LastIndex(body, `,"internet"`)]+value+"}")
		}
	}
	for _, invalid := range []string{`null`, `1`, `{}`, `[]`, `[""]`, `[null]`, `["radio0",null]`, `["radio0",""]`,
		`["radio0","radio0"]`, `["radio0","radio1","radio2"]`, `["radio0","invalid-id"]`, `["radio0",["nested"]]`} {
		check("POST", strings.Replace(wifiAdd, `"radio0"`, invalid, 1))
		check("PATCH", strings.Replace(wifiBands, `["radio0","radio1"]`, invalid, 1))
		check("DELETE", strings.Replace(wifiRemove, `["radio0"]`, invalid, 1))
	}
	check("POST", strings.Replace(wifiAdd, `"radio"`, `"secondary":"radio1","radio"`, 1))
	check("PATCH", strings.Replace(wifiBands, `["radio0","radio1"]`, `"radio0"`, 1))
	check("PATCH", strings.Replace(wifiBands, `"radio0"`, `["radio0"]`, 1))
	check("PATCH", strings.Replace(wifiBands, `"radios"`, `"radios":[],"radios"`, 1))
	check("PATCH", wifiTarget)
	for _, invalid := range []string{`null`, `"false"`, `0`, `[]`, `{}`, `false,"enabled":true`} {
		check("PATCH", strings.Replace(wifiDisable, "false", invalid, 1))
		check("POST", strings.TrimSuffix(wifiAdd, "}")+`,"enabled":`+invalid+"}")
	}
	for _, extra := range []string{`"radios":null`, `"radios":[]`, `"radios":["radio1"]`, `"internet":true`} {
		check("PATCH", strings.TrimSuffix(wifiDisable, "}")+","+extra+"}")
	}
	check("PATCH", strings.TrimSuffix(wifiBands, "}")+`,"enabled":null}`)
	check("PUT", strings.TrimSuffix(wifiToggle, "}")+`,"enabled":true}`)
	check("DELETE", wifiDisable)
	check("PUT", wifiBands)
	check("DELETE", wifiToggle)
	check("PUT", wifiTarget)
	for _, password := range []string{"1234567", strings.Repeat("a", 64), "1234567密", `\udc00abcdefg`, `abcde\nfg`, "\xffabcdefg"} {
		check("POST", strings.Replace(wifiAdd, " example-123 ", password, 1))
	}
	check("POST", strings.Replace(wifiAdd, "sae-mixed", "none", 1))
	check("POST", strings.Replace(wifiAdd, `,"password":" example-123 "`, "", 1))
	check("DELETE", strings.Replace(wifiRemove, `"id":"default_radio0",`, "", 1))
	check("DELETE", strings.Replace(wifiRemove, "default_radio0", "@wifi-iface[0]", 1))
	check("DELETE", wifiTarget)
	for _, invalid := range []string{`"radio0"`, `["radio1"]`, `["radio1","radio2"]`, `["radio0"],"expectedRadios":["radio0"]`} {
		check("DELETE", strings.Replace(wifiRemove, `["radio0"]`, invalid, 1))
	}
}

func TestWiFiFailures(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, req := range wifiRequests[1:] {
		method, body := req.method, req.body
		for cause, want := range map[error]int{openwrt.ErrInvalidWiFi: 400, openwrt.ErrWiFiConflict: 409, openwrt.ErrWiFiSharedLAN: 422, openwrt.ErrWiFiRollback: 500, errors.New("write failed"): 503} {
			r.writeErr = fmt.Errorf("private detail: %w", cause)
			if got := wifiRequest(h, c, method, body, nil); got.Code != want || got.Body.Len() != 0 {
				t.Errorf("%s: %d", method, got.Code)
			}
		}
	}
	r.writeErr = nil
	r.failure = errors.New("private detail")
	for _, req := range wifiRequests {
		method, body := req.method, req.body
		if got := wifiRequest(h, c, method, body, nil); got.Code != 503 || got.Body.Len() != 0 {
			t.Errorf("%s: %d", method, got.Code)
		}
	}
}
