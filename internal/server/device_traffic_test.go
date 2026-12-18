package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

func (r *fakeRouter) TrafficDaily(context.Context) (bool, error) {
	return r.zone != "monthly", r.failure
}
func (r *fakeRouter) TrafficDays(context.Context) ([]string, error) {
	return []string{"2026-12-18", "2026-12-16"}, nil
}
func (r *fakeRouter) TrafficDay(_ context.Context, day string) (map[string]openwrt.Traffic, error) {
	count := uint64(100)
	if day == "" {
		count = 12
	}
	return map[string]openwrt.Traffic{"02:ab:cd:ef:12:34": {Upload: count, Download: count * 2}}, r.failure
}

func TestDeviceTraffic(t *testing.T) {
	const path = "/api/session/device-traffic"
	const mac = "?mac=02%3AAB%3ACD%3AEF%3A12%3A34"
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		method, query string
		cookie        *http.Cookie
		want          int
	}{
		{"GET", mac, nil, 401}, {"PUT", mac, c, 405}, {"GET", "", c, 400}, {"GET", "?mac=01:00:00:00:00:01", c, 400},
		{"GET", mac + "&mac=other", c, 400},
	} {
		if got := settingRequest(h, tc.cookie, path+tc.query, tc.method, "", nil); got.Code != tc.want {
			t.Fatalf("%s %s: %d", tc.method, tc.query, got.Code)
		}
	}
	got := settingRequest(h, c, path+mac, "GET", "", nil)
	var data traffic.Report
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &data) != nil || data.MAC != "02:ab:cd:ef:12:34" ||
		data.Start.IsZero() || data.Totals[0].Upload != 12 || data.Totals[1].Download != 224 || data.Totals[4].Upload != 112 {
		t.Fatalf("traffic: %d %s", got.Code, got.Body)
	}
}

func TestUnavailableDeviceTraffic(t *testing.T) {
	for _, tc := range []struct {
		r    *fakeRouter
		want int
	}{
		{&fakeRouter{zone: "monthly"}, 409}, {&fakeRouter{}, 503}, {&fakeRouter{}, 424}, {&fakeRouter{}, 502},
	} {
		h := newHandler(t, tc.r)
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		switch tc.want {
		case 424:
			tc.r.failure = openwrt.ErrNLBWMissing
		case 502:
			tc.r.failure = openwrt.ErrNLBWStopped
		case 503:
			tc.r.failure = errors.New("unavailable")
		}
		got := settingRequest(h, c, "/api/session/device-traffic?mac=02:11:22:33:44:55", "GET", "", nil)
		if got.Code != tc.want {
			t.Fatalf("got %d, want %d", got.Code, tc.want)
		}
	}
}
