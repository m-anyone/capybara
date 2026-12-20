package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/openwrt"
)

const limitsPath = "/api/session/device-limits"
const limitsBody = `{"mac":"02:AB:CD:EF:12:34","upload":0,"download":10000000,"expected":{"upload":0,"download":0}}`

func (r *fakeRouter) DeviceLimits(context.Context) (openwrt.LimitConfig, error) {
	r.reads++
	return openwrt.LimitConfig{}, r.failure
}

func (r *fakeRouter) SetDeviceLimit(context.Context, openwrt.DeviceLimit, openwrt.DeviceLimit) error {
	r.writes++
	return r.writeErr
}

func TestDeviceLimitsAuthorization(t *testing.T) {
	checkSettingAuthorization(t, limitsPath, limitsBody)
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	for _, method := range []string{"GET", "PUT"} {
		got := settingRequest(h, c, limitsPath, method, limitsBody, func(header http.Header) { header.Set("Sec-Fetch-Site", "cross-site") })
		if got.Code != 403 {
			t.Fatalf("cross-site %s: %d", method, got.Code)
		}
	}
	a := h.(*api)
	a.activity.Lock()
	got := settingRequest(h, c, limitsPath, "PUT", limitsBody, nil)
	a.activity.Unlock()
	if got.Code != 503 || r.writes != 0 || r.reads != 0 {
		t.Fatalf("exclusive change: HTTP %d, %d reads, %d writes", got.Code, r.reads, r.writes)
	}
}

// 模拟设备保存后提供的真实状态, 包括卸载开关和规则是否生效.
type limitRouter struct {
	*fakeRouter
	config openwrt.LimitConfig
}

func (r *limitRouter) DeviceLimits(context.Context) (openwrt.LimitConfig, error) {
	r.reads++
	return r.config, nil
}

func (r *limitRouter) SetDeviceLimit(_ context.Context, expected, limit openwrt.DeviceLimit) error {
	current := openwrt.DeviceLimit{MAC: limit.MAC}
	if len(r.config.Limits) > 0 {
		current = r.config.Limits[0]
	}
	if current != expected {
		return openwrt.ErrLimitChanged
	}
	r.writes++
	r.config.Limits = nil
	if limit.Upload != 0 || limit.Download != 0 {
		r.config.Limits = []openwrt.DeviceLimit{limit}
	}
	return nil
}

func TestDeviceLimitsLifecycle(t *testing.T) {
	r := &limitRouter{fakeRouter: &fakeRouter{}, config: openwrt.LimitConfig{Offloading: true}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	check := func(method, body string, up, down int) {
		t.Helper()
		w := settingRequest(h, c, limitsPath, method, body, nil)
		var got openwrt.LimitConfig
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &got) != nil ||
			got.Limits == nil || got.Active != r.config.Active || got.Offloading != r.config.Offloading {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
		if up == 0 && down == 0 {
			if len(got.Limits) != 0 {
				t.Fatalf("empty: %s", w.Body)
			}
			return
		}
		want := openwrt.DeviceLimit{MAC: "02:ab:cd:ef:12:34", Upload: up, Download: down}
		if len(got.Limits) != 1 || got.Limits[0] != want {
			t.Fatalf("%s: %s", method, w.Body)
		}
	}
	check("GET", "", 0, 0)
	r.config.Active = true
	check("PUT", limitsBody, 0, 10000000)
	r.config.Offloading = false
	check("PUT", `{"mac":"02:ab:cd:ef:12:34","upload":1,"download":0,"expected":{"upload":0,"download":10000000}}`, 1, 0)
	check("GET", "", 1, 0)
	check("PUT", `{"mac":"02:ab:cd:ef:12:34","upload":0,"download":0,"expected":{"upload":1,"download":0}}`, 0, 0)
	if r.reads != 5 || r.writes != 3 {
		t.Fatalf("reads %d writes %d", r.reads, r.writes)
	}
}

func TestDeviceLimitInvalid(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	const mac = `"mac":"02:ab:cd:ef:12:34"`
	const rates = `"upload":0,"download":0`
	const expected = `"expected":{` + rates + `}`
	bodies := []string{
		`null`, `{}`, `[]`, `{` + rates + `,` + expected + `}`,
		`{` + mac + `,` + rates + `}`,
		`{` + mac + `,` + rates + `,` + expected + `,` + expected + `}`,
		`{` + mac + `,` + rates + `,"expected":null}`,
		`{` + mac + `,` + rates + `,"expected":[]}`,
		`{` + mac + `,` + rates + `,"expected":{` + mac + `,` + rates + `}}`,
		strings.Replace(limitsBody, "02:AB:CD:EF:12:34", "00:00:00:00:00:00", 1),
		strings.Replace(limitsBody, "02:AB:CD:EF:12:34", "01:ab:cd:ef:12:34", 1),
		strings.Replace(limitsBody, "02:AB:CD:EF:12:34", "02-ab-cd-ef-12-34", 1),
		limitsBody + "{}", limitsBody + strings.Repeat(" ", 1024),
	}
	// 新旧速率采用相同的格式和范围, 分别验证两层对象.
	for _, fields := range []string{
		`"upload":0`, `"download":0`, `"upload":null,"download":0`, `"upload":0,"download":null`,
		`"upload":1,` + rates, rates + `,"active":false`, `"Upload":0,"download":0`,
		`"upload":-1,"download":0`, `"upload":0,"download":10000001`,
		`"upload":1.5,"download":0`, `"upload":0,"download":"0"`,
	} {
		bodies = append(bodies, `{`+mac+`,`+fields+`,`+expected+`}`, `{`+mac+`,`+rates+`,"expected":{`+fields+`}}`)
	}
	for _, body := range bodies {
		got := settingRequest(h, c, limitsPath, "PUT", body, nil)
		if got.Code != 400 || r.writes != 0 || r.reads != 0 {
			t.Fatalf("accepted %.96q: HTTP %d", body, got.Code)
		}
	}
}

func TestDeviceLimitFailures(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	defer h.WaitForSetup()
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		method string
		errPtr *error
		err    error
		want   int
	}{
		{"PUT", &r.writeErr, openwrt.ErrInvalidLimit, 400},
		{"PUT", &r.writeErr, openwrt.ErrLimitChanged, 412},
		{"PUT", &r.writeErr, openwrt.ErrLimitUnavailable, 424},
		{"GET", &r.failure, openwrt.ErrLimitUnavailable, 424},
		{"PUT", &r.writeErr, errors.New("write failed"), 503},
		{"GET", &r.failure, errors.New("read failed"), 503},
		{"PUT", &r.failure, errors.New("readback failed"), 409},
		{"PUT", &r.failure, openwrt.ErrLimitUnavailable, 409},
	} {
		*tc.errPtr = fmt.Errorf("private detail: %w", tc.err)
		got := settingRequest(h, c, limitsPath, tc.method, limitsBody, nil)
		*tc.errPtr = nil
		if got.Code != tc.want || got.Body.Len() != 0 {
			t.Fatalf("%s: HTTP %d %s", tc.method, got.Code, got.Body)
		}
	}
}
