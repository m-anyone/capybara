package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
)

func archiveRequest(h http.Handler, c *http.Cookie, expected string) *httptest.ResponseRecorder {
	if expected == "" {
		return settingRequest(h, c, archivePath, "GET", "", nil)
	}
	return settingRequest(h, c, archivePath, "POST", `{"expected":"`+expected+`"}`, archiveHeaders)
}

func archiveHeaders(header http.Header) {
	header.Set("Origin", "http://example.com")
	header.Set("X-Capybara-Request", "1")
	header.Set("Content-Type", "application/json")
}

func TestArchiveRepairAuthorization(t *testing.T) {
	h := newHandler(t, &fakeRouter{}).(*api)
	defer h.WaitForSetup()
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	h.runtime.ScheduleTraffic = func(context.Context, bool, string) (openwrt.ArchiveSchedule, error) {
		t.Error("unconfirmed archive repair")
		return openwrt.ArchiveSchedule{}, nil
	}
	revision := openwrt.Revision("old")
	for _, expected := range []string{"", revision} {
		if got := archiveRequest(h, nil, expected); got.Code != 401 {
			t.Fatal(got.Code)
		}
	}
	for _, tc := range []struct {
		body string
		edit func(http.Header)
		want int
	}{
		{setupBody, archiveHeaders, 400},
		{`{"expected":"` + revision + `","command":"custom"}`, archiveHeaders, 400},
		{"", func(h http.Header) { archiveHeaders(h); h.Del("X-Capybara-Request") }, 403},
		{"", func(h http.Header) { archiveHeaders(h); h.Set("Origin", "http://other.invalid") }, 403},
	} {
		if got := settingRequest(h, c, archivePath, "POST", tc.body, tc.edit); got.Code != tc.want {
			t.Fatalf("status=%d, want=%d", got.Code, tc.want)
		}
	}
	checkSetup(t, archiveRequest(h, c, ""), 200, "idle", "")
	checkSetup(t, archiveRequest(h, c, revision), 202, "changed", "")
}

func TestArchiveRepairShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		other := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		revision := openwrt.Revision("before")
		release := make(chan struct{})
		calls := 0
		h.runtime.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
			calls++
			if expected == "" {
				return openwrt.ArchiveSchedule{Reason: "apply", Revision: revision}, openwrt.ErrCronStopped
			}
			if !apply || expected != revision {
				t.Error("unexpected archive action")
			}
			<-release
			return openwrt.ArchiveSchedule{}, nil
		}
		h.AdoptSystemConfig(t.Context())
		checkSetup(t, archiveRequest(h, c, openwrt.Revision("stale")), 202, "changed", "")
		checkSetup(t, archiveRequest(h, c, revision), 202, "running", "")
		synctest.Wait()
		// 同一时间到达的后台重试、另一端修复和安装, 只执行一次实际写入.
		time.Sleep(6 * time.Second)
		checkSetup(t, archiveRequest(h, other, revision), 202, "running", "")
		if got := setupRequest(h, other, "POST", setupBody, nil); got.Code != 503 {
			t.Fatal(got.Code)
		}
		assertBusy(t, h, c)
		if issue := archiveReport(t, h, c); issue == nil || issue.Revision != revision {
			t.Fatal("lost issue during repair")
		}
		close(release)
		synctest.Wait()
		checkSetup(t, archiveRequest(h, other, ""), 200, "success", "")
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if issue := archiveReport(t, h, c); issue != nil || calls != 2 {
			t.Fatal("duplicate apply or stale warning", calls, issue)
		}
	})
}

func TestArchiveRecheckAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		edited, verified := openwrt.Revision("edited"), openwrt.Revision("verified")
		h.runtime.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
			switch expected {
			case "":
				return openwrt.ArchiveSchedule{Reason: "conflict", Revision: edited}, nil
			case edited:
				if apply {
					t.Error("recheck must be read-only")
				}
				return openwrt.ArchiveSchedule{Reason: "absent", Revision: verified}, openwrt.ErrTrafficSetupChanged
			case verified:
				if !apply {
					t.Error("missing confirmed repair")
				}
				return openwrt.ArchiveSchedule{Reason: "apply", Revision: verified}, openwrt.ErrCronStopped
			}
			t.Error("unknown revision")
			return openwrt.ArchiveSchedule{}, nil
		}
		h.AdoptSystemConfig(t.Context())
		checkSetup(t, archiveRequest(h, c, edited), 202, "running", "")
		synctest.Wait()
		checkSetup(t, archiveRequest(h, c, ""), 200, "changed", "")
		if issue := archiveReport(t, h, c); issue == nil || issue.Reason != "absent" || issue.Retrying {
			t.Fatal(issue)
		}
		checkSetup(t, archiveRequest(h, c, verified), 202, "running", "")
		synctest.Wait()
		checkSetup(t, archiveRequest(h, c, ""), 200, "failed", "apply")
		if issue := archiveReport(t, h, c); issue == nil || !issue.Retrying {
			t.Fatal("manual repair should schedule retry")
		}
	})
}
