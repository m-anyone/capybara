package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
		h.runtime.RetryWiFi = func(ctx context.Context) bool {
			calls = append(calls, int(time.Since(start)/time.Second))
			return len(calls) < 6
		}
		h.AdoptSystemConfig(t.Context())
		synctest.Wait()
		// 首次尝试与独占操作重合, 延后重试. 等待时保留重启的机会.
		h.activity.Lock()
		time.Sleep(6 * time.Second)
		h.activity.Unlock()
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

func TestWiFiRecoveryResponses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{}
		h := newHandler(t, r).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		r.reads = 0
		calls := 0
		h.runtime.RetryWiFi = func(context.Context) bool { calls++; return false }
		for _, tc := range []struct {
			cause     error
			status    int
			recovered string
			retries   int
		}{
			{openwrt.ErrWiFiConflict, 409, "", 0},
			{openwrt.ErrWiFiEditRecovered, 409, "1", 0},
			{openwrt.ErrWiFiEditPending, 424, "", 1},
		} {
			r.writeErr = fmt.Errorf("private detail: %w", tc.cause)
			check := func(method string, w *httptest.ResponseRecorder) {
				t.Helper()
				if w.Code != tc.status || w.Header().Get("X-Capybara-WiFi-Recovered") != tc.recovered ||
					w.Header().Get("X-Request-ID") == "" || w.Body.Len() != 0 || r.reads != 0 {
					t.Fatalf("%s: HTTP %d, headers %v, reads=%d", method, w.Code, w.Header(), r.reads)
				}
				// 每次请求独立等待首轮扫描, 核对各写入入口的重试调度.
				time.Sleep(6 * time.Second)
				synctest.Wait()
				if calls != tc.retries {
					t.Fatalf("%s HTTP %d: retries=%d, want %d", method, tc.status, calls, tc.retries)
				}
				calls = 0
			}
			check("radio", settingRequest(h, c, radioPath, "PUT", radioBody, nil))
			check("device blocks", settingRequest(h, c, deviceBlocksPath, "PUT", deviceBlockBody, nil))
			for _, req := range wifiRequests[1:] {
				check(req.method, wifiRequest(h, c, req.method, req.body, nil))
			}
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
		h.runtime.RetryWiFi = func(ctx context.Context) bool {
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
		if calls != 1 || h.activity.TryLock() {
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
			wg.Go(h.scheduleWiFiRecovery)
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
		h.runtime.RetryWiFi = func(ctx context.Context) bool {
			<-ctx.Done()
			finished++
			return true
		}
		h.scheduleWiFiRecovery()
		time.Sleep(6 * time.Second)
		h.WaitForSetup()
		h.scheduleWiFiRecovery()
		time.Sleep(time.Minute)
		if finished != 1 || !h.activity.TryLock() {
			t.Fatalf("retry still active after shutdown: %d", finished)
		}
		h.activity.Unlock()
	})
}

func TestWiFiEditRetryDuringUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, call := testUpdate(t, &fakeUpdater{}, "1.0.0")
		calls := 0
		h.runtime.RetryWiFi = func(context.Context) bool { calls++; return false }
		h.scheduleWiFiRecovery()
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
