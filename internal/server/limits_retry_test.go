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

type retryLimitRouter struct {
	*fakeRouter
	refresh func(context.Context) error
}

func (r *retryLimitRouter) RefreshDeviceLimits(ctx context.Context) error {
	return r.refresh(ctx)
}

func TestDeviceLimitRetryAtStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{}
		h := newHandler(t, r).(*api)
		defer h.WaitForSetup()
		start := time.Now()
		var attempts []int
		h.router = &retryLimitRouter{r, func(context.Context) error {
			attempts = append(attempts, int(time.Since(start)/time.Second))
			if len(attempts) <= 3 {
				return errors.New("private detail")
			}
			return nil
		}}
		var logs bytes.Buffer
		h.logs = diagnostics.New(&logs, &logs)
		h.AdoptSystemConfig(t.Context())
		// 启动时同步一次, 之后退避重试, 直到第 35 秒恢复.
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if !slices.Equal(attempts, []int{0, 5, 15, 35}) {
			t.Fatalf("attempts: %v", attempts)
		}
		got := logs.String()
		if strings.Count(got, `"action":"devices.refresh","result":"failed"`) != 1 ||
			strings.Count(got, `"action":"devices.refresh","result":"recovered"`) != 1 ||
			strings.Contains(got, "private detail") {
			t.Fatalf("unexpected logs: %s", got)
		}
	})
}

func TestDeviceLimitRetryOnPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{writeErr: errors.Join(openwrt.ErrLimitPending, openwrt.ErrLimitUnavailable)}
		h := newHandler(t, r).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		for range 3 {
			w := settingRequest(h, c, limitsPath, "PUT", limitsBody, nil)
			if w.Code != http.StatusConflict || w.Body.Len() != 0 || failureReason("devices.limit", w.Code) != "config_changed" {
				t.Fatalf("pending limit: HTTP %d %s", w.Code, w.Body.String())
			}
		}
		// 多次设置合并为一次恢复, 系统忙时保留待处理的工作.
		h.migration.Lock()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if r.limitMigrations != 0 {
			t.Fatal("started during migration")
		}
		h.migration.Unlock()
		time.Sleep(time.Minute)
		synctest.Wait()
		if r.limitMigrations != 1 || r.writes != 3 {
			t.Fatalf("syncs %d, writes %d", r.limitMigrations, r.writes)
		}
	})
}

func TestDeviceLimitConflictRequiresReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		current := openwrt.DeviceLimit{MAC: "02:ab:cd:ef:12:34", Upload: 5000, Download: 2000}
		r := &limitRouter{fakeRouter: &fakeRouter{}, config: openwrt.LimitConfig{
			Active: true, Limits: []openwrt.DeviceLimit{current},
		}}
		h := newHandler(t, r.fakeRouter).(*api)
		h.router = r
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		r.reads = 0
		// 手机已将下载从 20 Mbps 调整为 2 Mbps. 电脑用旧值提交修改或取消都需重新确认.
		for _, body := range []string{
			limitsBody,
			`{"mac":"02:AB:CD:EF:12:34","upload":1000,"download":20000,"expected":{"upload":5000,"download":20000}}`,
			`{"mac":"02:AB:CD:EF:12:34","upload":0,"download":0,"expected":{"upload":5000,"download":20000}}`,
		} {
			w := settingRequest(h, c, limitsPath, "PUT", body, nil)
			if w.Code != http.StatusPreconditionFailed || w.Body.Len() != 0 || failureReason("devices.limit", w.Code) != "conflict" {
				t.Fatalf("stale limit: HTTP %d %s", w.Code, w.Body.String())
			}
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if r.reads != 0 || r.writes != 0 || r.limitMigrations != 0 || h.limitPending.Load() != 0 {
			t.Fatalf("reads %d, writes %d, syncs %d", r.reads, r.writes, r.limitMigrations)
		}
		const confirmed = `{"mac":"02:AB:CD:EF:12:34","upload":1000,"download":2000,"expected":{"upload":5000,"download":2000}}`
		w := settingRequest(h, c, limitsPath, "PUT", confirmed, nil)
		current.Upload = 1000
		if w.Code != http.StatusOK || r.writes != 1 || !slices.Equal(r.config.Limits, []openwrt.DeviceLimit{current}) {
			t.Fatalf("confirmed limit: HTTP %d %s", w.Code, w.Body.String())
		}
	})
}

func TestDeviceLimitRetryWhenInactive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &limitRouter{fakeRouter: &fakeRouter{}}
		h := newHandler(t, r.fakeRouter).(*api)
		h.router = r
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		if w := settingRequest(h, c, limitsPath, "PUT", limitsBody, nil); w.Code != http.StatusConflict {
			t.Fatalf("inactive rules: HTTP %d", w.Code)
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if r.limitMigrations != 1 || r.writes != 1 {
			t.Fatalf("syncs %d, writes %d", r.limitMigrations, r.writes)
		}
	})
}

func TestDeviceLimitRetryOnReadbackFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{}
		h := newHandler(t, r).(*api)
		defer h.WaitForSetup()
		release := make(chan struct{})
		h.router = &retryLimitRouter{r, func(ctx context.Context) error {
			r.limitMigrations++
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		}}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		r.failure = errors.New("readback failed")
		save := func() {
			t.Helper()
			if w := settingRequest(h, c, limitsPath, "PUT", limitsBody, nil); w.Code != http.StatusConflict {
				t.Fatalf("failed readback: HTTP %d", w.Code)
			}
		}
		save()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		// 首次核对期间出现新的回读失败, 需要再核对一次才能确认恢复.
		save()
		close(release)
		synctest.Wait()
		if h.limitPending.Load() == 0 {
			t.Fatal("first recovery cleared a newer failure")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if h.limitPending.Load() != 0 || r.limitMigrations != 2 || r.writes != 2 {
			t.Fatalf("syncs %d, writes %d", r.limitMigrations, r.writes)
		}
	})
}

func TestDeviceLimitRetryAlongsideWiFi(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{}
		h := newHandler(t, r).(*api)
		h.router = &retryLimitRouter{r, func(ctx context.Context) error {
			r.limitMigrations++
			<-ctx.Done()
			return ctx.Err()
		}}
		wifiCalls := 0
		h.runtime.RetryWiFiEdits = func(ctx context.Context) bool {
			wifiCalls++
			<-ctx.Done()
			return true
		}
		schedule := func() {
			h.scheduleRetry(&h.limitRetries, h.refreshDeviceLimits)
			h.scheduleWiFiEdits()
		}
		schedule()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		// 两项工作都在等待, 退出应同时取消它们并收回系统锁.
		stop := time.Now()
		h.WaitForSetup()
		if time.Since(stop) != 0 || !h.migration.TryLock() {
			t.Fatal("shutdown stalled")
		}
		h.migration.Unlock()
		schedule()
		time.Sleep(time.Minute)
		if r.limitMigrations != 1 || wifiCalls != 1 {
			t.Fatalf("limits %d, wifi %d", r.limitMigrations, wifiCalls)
		}
	})
}
