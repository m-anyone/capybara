package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

const zonePath = "/api/session/timezone"
const zoneBody = `{"zone":"Asia/Shanghai"}`

func (r *fakeRouter) Timezones(context.Context) (openwrt.Timezones, error) {
	return openwrt.Timezones{Current: r.zone, Zones: []string{"UTC", "Asia/Shanghai"}}, r.zoneErr
}

func (r *fakeRouter) RecoverTimezone(context.Context) error { return nil }

func (r *fakeRouter) SetTimezone(_ context.Context, zone string) error {
	if zone != "UTC" && zone != "Asia/Shanghai" {
		return openwrt.ErrInvalidTimezone
	}
	r.writes++
	if r.writeErr != nil {
		return r.writeErr
	}
	r.zone = zone
	return nil
}

func TestTimezoneLifecycle(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(method, body, want string) {
		t.Helper()
		got := settingRequest(h, c, zonePath, method, body, nil)
		if got.Code != 200 || got.Header().Get("Content-Type") != "application/json" ||
			len(got.Result().Cookies()) != 0 || strings.TrimSpace(got.Body.String()) != want {
			t.Fatalf("%s: %d %s", method, got.Code, got.Body)
		}
	}
	check("GET", "", `{"current":"UTC","zones":["UTC","Asia/Shanghai"],"routerTime":"2026-12-18T08:05:00Z"}`)
	saved := `{"current":"Asia/Shanghai","zones":["UTC","Asia/Shanghai"],"routerTime":"2026-12-18T16:05:00+08:00"}`
	check("PUT", zoneBody, saved)
	check("GET", "", saved)
	plan := planRequest(h, c, "GET", "", nil)
	if r.writes != 1 || r.zone != "Asia/Shanghai" || !strings.Contains(plan.Body.String(), "16:05:00+08:00") {
		t.Fatal("time zone change not reflected in reboot plan")
	}
}

func TestTimezoneAuthorization(t *testing.T) {
	checkSettingAuthorization(t, zonePath, zoneBody)
}

func TestTimezoneValidationAndFailures(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, body := range []string{
		"null", "{}", `{"zone":null}`, `{"zone":""}`, `{"zone":42}`, `{"zone":"Unknown"}`,
		`{"zone":"UTC","zone":"UTC"}`, `{"Zone":"UTC"}`, `{"zone":"UTC","extra":true}`,
		zoneBody + "{}", zoneBody + strings.Repeat(" ", 512),
	} {
		got := settingRequest(h, c, zonePath, "PUT", body, nil)
		if got.Code != 400 || r.writes != 0 {
			t.Fatalf("%q: %d writes=%d", body, got.Code, r.writes)
		}
	}
	for _, tc := range []struct {
		method string
		cause  *error
	}{
		{"PUT", &r.writeErr}, {"GET", &r.zoneErr}, {"GET", &r.failure},
	} {
		*tc.cause = errors.New("device unavailable")
		got := settingRequest(h, c, zonePath, tc.method, zoneBody, nil)
		*tc.cause = nil
		if got.Code != 503 || got.Body.Len() != 0 || r.zone != "UTC" {
			t.Fatalf("%s: %d %s", tc.method, got.Code, got.Body)
		}
	}
}
