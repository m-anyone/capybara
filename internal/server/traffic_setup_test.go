package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
)

func (r *fakeRouter) SetupTraffic(ctx context.Context, _ string) error {
	return r.setupTraffic(ctx)
}

const setupPath = sessionPath + "/traffic-setup"
const setupBody = `{"expected":"missing"}`

func setupRequest(h http.Handler, c *http.Cookie, method, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, setupPath, strings.NewReader(body))
	if method == "POST" {
		req.Header.Set("Origin", "http://example.com")
		req.Header.Set("X-Capybara-Request", "1")
		req.Header.Set("Content-Type", "application/json")
	}
	if c != nil {
		req.AddCookie(c)
	}
	if edit != nil {
		edit(req)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func checkSetup(t *testing.T, w *httptest.ResponseRecorder, code int, state, reason string) {
	t.Helper()
	var actual setupStatus
	if json.Unmarshal(w.Body.Bytes(), &actual) != nil || (state == "failed" && len(actual.RequestID) != 16) || (state != "failed" && actual.RequestID != "") {
		t.Fatal("invalid task request id")
	}
	want, _ := json.Marshal(setupStatus{State: state, Reason: reason, RequestID: actual.RequestID})
	if w.Code != code || strings.TrimSpace(w.Body.String()) != string(want) || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %q, want %d %q", w.Code, w.Body, code, want)
	}
}

func TestTrafficSetupAuthorization(t *testing.T) {
	var calls atomic.Int32
	r := &fakeRouter{setupTraffic: func(context.Context) error { calls.Add(1); return nil }}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, method := range []string{"GET", "POST"} {
		for _, tc := range []struct {
			cookie *http.Cookie
			body   string
			edit   func(*http.Request)
			want   int
		}{
			{nil, "", nil, 401},
			{&http.Cookie{Name: c.Name, Value: "invalid"}, "", nil, 401},
			{c, "", func(r *http.Request) { r.Header.Set("Origin", "http://other.invalid") }, 403},
			{c, "", func(r *http.Request) { r.Header.Set("Origin", "null") }, 403},
			{c, "", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
			{c, "", func(r *http.Request) { r.URL.RawQuery = "package=other" }, 400},
			{c, "{}", nil, 400},
			{c, `{"expected":"invalid"}`, nil, 400},
			{c, `{"expected":"monthly","expected":"missing"}`, nil, 400},
			{c, `{"expected":"stopped","package":"other"}`, nil, 400},
			{c, " ", func(r *http.Request) { r.ContentLength = -1; r.TransferEncoding = []string{"chunked"} }, 400},
		} {
			if got := setupRequest(h, tc.cookie, method, tc.body, tc.edit); got.Code != tc.want {
				t.Fatalf("%s: got %d want %d", method, got.Code, tc.want)
			}
		}
	}
	if w := setupRequest(h, c, "POST", "", nil); w.Code != 400 {
		t.Fatal("missing expected state")
	}
	if w := setupRequest(h, c, "POST", setupBody, func(r *http.Request) { r.Header.Del("X-Capybara-Request") }); w.Code != 403 {
		t.Fatal("missing header")
	}
	if w := setupRequest(h, c, "POST", setupBody, func(r *http.Request) { r.Header.Del("Origin") }); w.Code != 403 {
		t.Fatal("missing origin and fetch metadata")
	}
	if w := setupRequest(h, c, "PUT", "", nil); w.Code != 405 || w.Header().Get("Allow") != "GET, POST" {
		t.Fatal("allowed methods")
	}
	checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "idle", "")
	r.version[0]++
	if w := setupRequest(h, c, "POST", setupBody, nil); w.Code != 401 {
		t.Fatal("stale session")
	}
	h.WaitForSetup()
	if calls.Load() != 0 {
		t.Fatal("unexpected setup")
	}
}

func TestTrafficSetupShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		h := newHandler(t, &fakeRouter{setupTraffic: func(ctx context.Context) error {
			calls.Add(1)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}})
		login := func() *http.Cookie { return request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0] }
		first, second := login(), login()
		ctx, cancel := context.WithCancel(t.Context())
		checkSetup(t, setupRequest(h, first, "POST", setupBody, func(r *http.Request) {
			*r = *r.WithContext(ctx)
			r.Header.Set("Origin", "null")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
		}), 202, "running", "")
		cancel()
		var wg sync.WaitGroup
		var results [4]*httptest.ResponseRecorder
		for i := range results {
			wg.Go(func() {
				results[i] = setupRequest(h, second, "POST", setupBody, nil)
			})
		}
		wg.Wait()
		for _, w := range results {
			checkSetup(t, w, 202, "running", "")
		}
		checkSetup(t, setupRequest(h, second, "GET", "", nil), 200, "running", "")
		stopped := make(chan struct{})
		go func() { h.WaitForSetup(); close(stopped) }()
		synctest.Wait()
		select {
		case <-stopped:
			t.Fatal("setup interrupted")
		default:
		}
		close(release)
		<-stopped
		if calls.Load() != 1 {
			t.Fatalf("got %d calls", calls.Load())
		}
		checkSetup(t, setupRequest(h, second, "GET", "", nil), 200, "success", "")
		if got := setupRequest(h, first, "POST", setupBody, nil); got.Code != 503 {
			t.Fatalf("shutdown: %d", got.Code)
		}
	})
}

type changedSetupRouter struct {
	*fakeRouter
	expected string
}

func (r *changedSetupRouter) SetupTraffic(_ context.Context, expected string) error {
	r.expected = expected
	return openwrt.ErrTrafficSetupChanged
}

func TestTrafficSetupChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &changedSetupRouter{fakeRouter: &fakeRouter{}}
		h := newHandler(t, r.fakeRouter).(*api)
		defer h.WaitForSetup()
		h.router = r
		h.runtime.ScheduleTraffic = func(context.Context, bool, string) (openwrt.ArchiveSchedule, error) {
			t.Error("unexpected schedule change")
			return openwrt.ArchiveSchedule{}, nil
		}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		for _, expected := range []string{"missing", "stopped", "monthly", "mismatch"} {
			body := fmt.Sprintf(`{"expected":%q}`, expected)
			checkSetup(t, setupRequest(h, c, "POST", body, nil), 202, "running", "")
			synctest.Wait()
			checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "changed", "")
			if r.expected != expected {
				t.Fatalf("expected %q, got %q", expected, r.expected)
			}
		}
	})
}

func TestTrafficSetupFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var failure error
		h := newHandler(t, &fakeRouter{setupTraffic: func(ctx context.Context) error {
			if errors.Is(failure, context.DeadlineExceeded) {
				<-ctx.Done()
				return openwrt.ErrPackageInstall
			}
			if failure != nil {
				return fmt.Errorf("private package manager output: %w", failure)
			}
			return nil
		}})
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		for _, tc := range []struct {
			err    error
			reason string
		}{
			{openwrt.ErrPackageInstall, "install"}, {openwrt.ErrNLBWMissing, "install"},
			{openwrt.ErrTrafficConfig, "config"}, {openwrt.ErrNLBWMismatch, "config"},
			{openwrt.ErrTrafficStart, "start"}, {openwrt.ErrNLBWStopped, "start"},
			{errors.New("details"), "unknown"}, {context.DeadlineExceeded, "timeout"},
		} {
			failure = tc.err
			checkSetup(t, setupRequest(h, c, "POST", setupBody, nil), 202, "running", "")
			synctest.Wait()
			if tc.reason == "timeout" {
				time.Sleep(3*time.Minute - time.Second)
				checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "running", "")
				time.Sleep(time.Second)
				synctest.Wait()
			}
			checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "failed", tc.reason)
		}
		failure = nil
		checkSetup(t, setupRequest(h, c, "POST", setupBody, nil), 202, "running", "")
		synctest.Wait()
		checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "success", "")
	})
}

func TestTrafficSetupArchiveDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{setupTraffic: func(context.Context) error {
			time.Sleep(3*time.Minute - time.Second)
			return nil
		}}).(*api)
		defer h.WaitForSetup()
		var calls atomic.Int32
		h.runtime.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
			if calls.Add(1) == 1 {
				<-ctx.Done()
				return openwrt.ArchiveSchedule{Reason: "timeout", Revision: openwrt.Revision("timeout")}, ctx.Err()
			}
			return openwrt.ArchiveSchedule{}, nil
		}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		checkSetup(t, setupRequest(h, c, "POST", setupBody, nil), 202, "running", "")
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "success", "")
		if issue := h.archiveIssue(t.Context()); issue == nil || !issue.Retrying || issue.Reason != "timeout" {
			t.Fatal("missing retry after setup deadline", issue)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if calls.Load() != 2 || h.archiveIssue(t.Context()) != nil {
			t.Fatal("schedule did not recover")
		}
	})
}

func TestTrafficScheduleAdoptionAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		h := newHandler(t, &fakeRouter{setupTraffic: func(context.Context) error { return nil }}).(*api)
		defer h.WaitForSetup()
		h.runtime.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
			if calls.Add(1) < 3 {
				return openwrt.ArchiveSchedule{Reason: "apply", Revision: openwrt.Revision("old")}, openwrt.ErrCronStopped
			}
			return openwrt.ArchiveSchedule{}, nil
		}
		h.AdoptSystemConfig(t.Context())
		if calls.Load() != 1 {
			t.Fatal("missing upgrade", calls.Load())
		}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		checkSetup(t, setupRequest(h, c, "POST", setupBody, nil), 202, "running", "")
		synctest.Wait()
		checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "success", "")
		if issue := h.archiveIssue(t.Context()); calls.Load() != 2 || issue == nil || !issue.Retrying {
			t.Fatal("expected independent archive warning", calls.Load(), issue)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if calls.Load() != 3 || h.archiveIssue(t.Context()) != nil {
			t.Fatal("missing automatic schedule recovery", calls.Load())
		}
	})
}
