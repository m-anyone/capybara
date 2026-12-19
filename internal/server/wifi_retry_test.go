package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/rebootlock"
)

func TestWiFiEditRetryBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		start := time.Now()
		var calls []int
		h.runtime.RetryWiFiEdits = func(ctx context.Context) bool {
			calls = append(calls, int(time.Since(start)/time.Second))
			return len(calls) < 6
		}
		h.AdoptSystemConfig(t.Context())
		synctest.Wait()
		// 首次尝试与配置迁移重合, 延后重试. 等待时保留重启的机会.
		h.migration.Lock()
		time.Sleep(6 * time.Second)
		h.migration.Unlock()
		if lock, err := rebootlock.Reboot(activityPath); err != nil {
			t.Fatal(err)
		} else {
			lock.Close()
		}
		time.Sleep(6 * time.Minute)
		synctest.Wait()
		if !slices.Equal(calls, []int{15, 35, 75, 135, 195, 255}) {
			t.Fatalf("retry times in seconds: %v", calls)
		}
	})
}

func TestWiFiEditRetryOnPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{writeErr: openwrt.ErrWiFiEditPending}
		h := newHandler(t, r).(*api)
		defer h.WaitForSetup()
		release := make(chan struct{})
		calls := 0
		h.runtime.RetryWiFiEdits = func(ctx context.Context) bool {
			calls++
			if calls == 1 {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return false
		}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		w := wifiRequest(h, c, "PATCH", wifiUpdateBody, nil)
		if w.Code != http.StatusFailedDependency || w.Body.Len() != 0 || failureReason("wifi.edit", w.Code) != "config_changed" {
			t.Fatalf("pending edit: HTTP %d %s", w.Code, w.Body.String())
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if calls != 1 || h.migration.TryLock() {
			t.Fatalf("missing active recovery: %d", calls)
		}
		if lock, err := rebootlock.Reboot(activityPath); !errors.Is(err, rebootlock.ErrBusy) {
			if lock != nil {
				lock.Close()
			}
			t.Fatalf("recovery must hold reboot guard: %v", err)
		}
		// 扫描进行时并发收到多个新操作. 首轮完成后需额外核对一次.
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(h.scheduleWiFiEdits)
		}
		wg.Wait()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("overlapping retries: %d", calls)
		}
		close(release)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if calls != 2 {
			t.Fatalf("coalesced retries: %d", calls)
		}
	})
}

func TestWiFiEditRetryStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		var finished int
		h.runtime.RetryWiFiEdits = func(ctx context.Context) bool {
			<-ctx.Done()
			finished++
			return true
		}
		h.scheduleWiFiEdits()
		time.Sleep(6 * time.Second)
		h.WaitForSetup()
		h.scheduleWiFiEdits()
		time.Sleep(time.Minute)
		if finished != 1 || !h.migration.TryLock() {
			t.Fatalf("retry still active after shutdown: %d", finished)
		}
		h.migration.Unlock()
	})
}

func TestWiFiEditRetryDuringUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, call := testUpdate(t, &fakeUpdater{}, "1.0.0")
		calls := 0
		h.runtime.RetryWiFiEdits = func(context.Context) bool { calls++; return false }
		h.scheduleWiFiEdits()
		call(checkBody, 202)
		waitUpdate(t, h)
		call(downloadBody, 202)
		waitUpdate(t, h)
		call(restartBody, 202)
		waitUpdate(t, h)
		time.Sleep(time.Minute)
		h.WaitForSetup()
		time.Sleep(time.Minute)
		if calls != 0 {
			t.Fatalf("ran while updating: %d", calls)
		}
	})
}
