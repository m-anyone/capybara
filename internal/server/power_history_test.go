package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"capybara/internal/openwrt"
)

func (r *fakeRouter) BootInfo(ctx context.Context) (openwrt.BootInfo, error) {
	now, err := r.LocalTime(ctx)
	return openwrt.BootInfo{ID: "current-boot", Started: now.Add(-time.Hour), Now: now}, err
}

func TestPowerHistory(t *testing.T) {
	db := openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db"))
	router := &fakeRouter{}
	h := New(router, fstest.MapFS{}, db)
	const path = "/api/session/power-history"
	if got := settingRequest(h, nil, path, "GET", "", nil); got.Code != 401 {
		t.Fatalf("anonymous request: %d", got.Code)
	}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, method := range []string{"PUT", "POST", "DELETE"} {
		if got := settingRequest(h, c, path, method, "", nil); got.Code != 405 || got.Header().Get("Allow") != "GET" {
			t.Fatalf("%s: %d", method, got.Code)
		}
	}
	start := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	if err := db.RecordShutdown(t.Context(), "normal", start.Add(time.Hour), start.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	const want = `{"history":[{"started":"2026-12-18T15:05:00+08:00","stopped":null,"current":true},{"started":"2026-12-15T13:00:00Z","stopped":"2026-12-15T14:00:00Z","current":false}]}`
	for range 2 {
		got := settingRequest(h, c, path, http.MethodGet, "", nil)
		if got.Code != 200 || strings.TrimSpace(got.Body.String()) != want {
			t.Fatalf("history: %d %s", got.Code, got.Body)
		}
	}
	// 切换设备时区后本次开机时间随设备更新, 读取过程中数据库只保留已结束的周期.
	router.zone = "UTC"
	got := settingRequest(h, c, path, http.MethodGet, "", nil)
	if got.Code != 200 || !strings.Contains(got.Body.String(), "2026-12-18T07:05:00Z") {
		t.Fatalf("updated device clock: %d %s", got.Code, got.Body)
	}
	if saved, err := db.PowerHistory(t.Context(), "another-boot"); err != nil || len(saved) != 1 || saved[0].Stopped == nil {
		t.Fatalf("persisted history: %+v %v", saved, err)
	}
	router.failure = errors.New("clock unavailable")
	if got := settingRequest(h, c, path, http.MethodGet, "", nil); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("no clock: %d", got.Code)
	}
}
