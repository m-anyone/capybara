package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

type recoveryZoneRouter struct {
	*fakeRouter
	recover func(context.Context) error
}

func (r *recoveryZoneRouter) RecoverTimezone(ctx context.Context) error { return r.recover(ctx) }

func TestTimezoneRecoveryAtStartup(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		attempts []int
	}{
		{"idle", nil, []int{0}},
		{"conflict", openwrt.ErrTimezoneConflict, []int{0}},
		{"retry", errors.New("private recovery error"), []int{0, 5, 15}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &fakeRouter{}
				h := newHandler(t, r).(*api)
				defer h.WaitForSetup()
				var logs bytes.Buffer
				h.logs = diagnostics.New(&logs, &logs)
				start := time.Now()
				var attempts []int
				h.router = &recoveryZoneRouter{r, func(context.Context) error {
					attempts = append(attempts, int(time.Since(start)/time.Second))
					if len(attempts) <= 2 {
						return tc.err
					}
					return nil
				}}
				h.AdoptSystemConfig(t.Context())
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				if !slices.Equal(attempts, tc.attempts) || r.limitMigrations != 1 {
					t.Fatal(attempts, r.limitMigrations)
				}
				got := logs.String()
				if strings.Contains(got, "private") || (tc.err == nil && strings.Contains(got, "system.timezone_recovery")) ||
					(tc.name == "retry" && strings.Count(got, `"result":"retry"`) != 1) ||
					(tc.name == "conflict" && !strings.Contains(got, `"reason":"timezone_conflict"`)) {
					t.Fatal(got)
				}
			})
		})
	}
}

func TestTimezoneRetryAfterSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{zone: "UTC", writeErr: openwrt.ErrCronStopped}
		h := newHandler(t, r).(*api)
		defer h.WaitForSetup()
		var attempts []int
		start := time.Now()
		h.router = &recoveryZoneRouter{r, func(context.Context) error {
			attempts = append(attempts, int(time.Since(start)/time.Second))
			return openwrt.ErrTimezoneConflict
		}}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		save := func(want int, reason string) {
			t.Helper()
			w := settingRequest(h, c, zonePath, "PUT", zoneBody, nil)
			if w.Code != want || w.Body.Len() != 0 || failureReason("system.timezone", w.Code) != reason {
				t.Fatalf("HTTP %d %s", w.Code, w.Body)
			}
		}
		save(http.StatusBadGateway, "cron_restart")
		time.Sleep(10 * time.Second)
		// 同时包含旧故障和待恢复状态时, 以待恢复为准. 系统忙时保留一次待处理工作.
		r.writeErr = errors.Join(openwrt.ErrCronStopped, openwrt.ErrTimezonePending)
		for range 3 {
			save(http.StatusConflict, "timezone_pending")
		}
		h.migration.Lock()
		time.Sleep(6 * time.Second)
		h.migration.Unlock()
		time.Sleep(time.Minute)
		synctest.Wait()
		if !slices.Equal(attempts, []int{25}) || r.zone != "UTC" {
			t.Fatal(attempts, r.zone)
		}
	})
}

func TestTimezoneRetryStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{writeErr: openwrt.ErrTimezonePending}
		h := newHandler(t, r).(*api)
		var stopped bool
		h.router = &recoveryZoneRouter{r, func(ctx context.Context) error {
			<-ctx.Done()
			stopped = errors.Is(ctx.Err(), context.Canceled)
			return ctx.Err()
		}}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		settingRequest(h, c, zonePath, "PUT", zoneBody, nil)
		time.Sleep(6 * time.Second)
		h.WaitForSetup()
		if !stopped || !h.migration.TryLock() {
			t.Fatal("active recovery after shutdown")
		}
		h.migration.Unlock()
	})
}
