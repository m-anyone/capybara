package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
)

const recoveryPath = sessionPath + "/recovery"

func readRecovery(t *testing.T, h *api, c *http.Cookie) recoveryReport {
	t.Helper()
	w := settingRequest(h, c, recoveryPath, "GET", "", nil)
	var report recoveryReport
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil || !openwrt.ValidRevision(report.Revision) || report.Tasks == nil {
		t.Fatal(w.Code, w.Body)
	}
	return report
}

func TestRecoveryAuthorization(t *testing.T) {
	h := newHandler(t, &fakeRouter{}).(*api)
	defer h.WaitForSetup()
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	report := readRecovery(t, h, c)
	if len(report.Tasks) != 0 {
		t.Fatal(report)
	}
	body := `{"id":"wifi","expected":"` + report.Revision + `"}`
	for _, tc := range []struct {
		method, body string
		cookie       *http.Cookie
		edit         func(http.Header)
		want         int
	}{
		{"GET", "", nil, nil, 401}, {"POST", body, nil, archiveHeaders, 401},
		{"PUT", "", c, nil, 405}, {"POST", body, c, nil, 403},
		{"POST", body, c, func(header http.Header) { archiveHeaders(header); header.Set("Origin", "https://other.invalid") }, 403},
		{"GET", "invalid", c, nil, 400},
		{"POST", strings.Replace(body, "wifi", "all", 1), c, archiveHeaders, 400},
		{"POST", strings.Replace(body, report.Revision, "bad", 1), c, archiveHeaders, 400},
		{"POST", strings.Replace(body, "}", `,"force":true}`, 1), c, archiveHeaders, 400},
		{"POST", body, c, archiveHeaders, 412},
	} {
		if w := settingRequest(h, tc.cookie, recoveryPath, tc.method, tc.body, tc.edit); w.Code != tc.want {
			t.Errorf("%s got %d want %d", tc.method, w.Code, tc.want)
		}
	}
}

func TestRecoveryManualAndAutomaticShareWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		var state atomic.Uint32
		state.Store(uint32(openwrt.WiFiBlocked))
		h.runtime.WiFiRecoveryStatus = func() openwrt.WiFiRecovery { return openwrt.WiFiRecovery(state.Load()) }
		var calls atomic.Int32
		resume := make(chan struct{})
		h.runtime.RetryWiFi = func(ctx context.Context) bool {
			if calls.Add(1) == 1 {
				select {
				case <-resume:
				case <-ctx.Done():
				}
				state.Store(uint32(openwrt.WiFiRetry))
				return true
			}
			state.Store(uint32(openwrt.WiFiRecovered))
			return false
		}
		h.AdoptSystemConfig(t.Context())
		time.Sleep(time.Minute)
		current := readRecovery(t, h, c)
		if len(current.Tasks) != 1 || current.Tasks[0].State != "blocked" || calls.Load() != 0 {
			t.Fatal(current, calls.Load())
		}
		body := `{"id":"wifi","expected":"` + current.Revision + `"}`
		send := func(want int) {
			t.Helper()
			w := settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders)
			if w.Code != want || want == 202 && !strings.Contains(w.Body.String(), `"state":"running"`) {
				t.Fatal(w.Code, w.Body)
			}
		}
		h.migration.Lock()
		send(503)
		h.migration.Unlock()
		send(202)
		synctest.Wait()
		send(503)
		assertBusy(t, h, c)
		close(resume)
		synctest.Wait()
		send(412)
		if tasks := readRecovery(t, h, c).Tasks; len(tasks) != 1 || tasks[0].State != "waiting" {
			t.Fatal(tasks)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if calls.Load() != 2 || len(readRecovery(t, h, c).Tasks) != 0 {
			t.Fatal("unexpected manual or background count", calls.Load())
		}
		send(412)
	})
}

func TestRecoveryInvalidSnapshotRequiresReview(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		ctx := t.Context()
		// 两份记录可由 SQLite 读取, 但内容缺少回滚所需的正式字段.
		if err := h.db.BeginConfigImport(ctx, []byte("{}"), []byte("{}")); err != nil {
			t.Fatal(err)
		}
		if err := h.db.SetConfigImportPending(ctx, 1<<importPlanStep); err != nil {
			t.Fatal(err)
		}
		paused := false
		h.runtime.PauseReboot = func(pause bool) error { paused = pause; return nil }
		h.AdoptSystemConfig(ctx)
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		status := readRecovery(t, h, c)
		if !paused || len(status.Tasks) != 1 || status.Tasks[0].State != "blocked" {
			t.Fatal(paused, status)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if readRecovery(t, h, c).Revision != status.Revision || configRequest(h, c, "GET", "", nil).Code != 503 {
			t.Fatal("invalid snapshot retried or exported")
		}
		// 管理员核对并修复数据库后, 重新检查既有任务, 核对完成才解除暂停.
		if err := h.db.FinishConfigImport(ctx, nil); err != nil {
			t.Fatal(err)
		}
		check := func(expected string) int {
			body := `{"id":"import","expected":"` + expected + `"}`
			return settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders).Code
		}
		if check(status.Revision) != 412 || check(readRecovery(t, h, c).Revision) != 202 {
			t.Fatal("missing recheck after external recovery")
		}
		synctest.Wait()
		if paused || len(readRecovery(t, h, c).Tasks) != 0 {
			t.Fatal("marker remained after recheck")
		}
	})
}
