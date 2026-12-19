package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"capybara/internal/diagnostics"
	"capybara/internal/rebootlock"
	"capybara/internal/update"
)

func TestUpdateSpaceFailureAndRetry(t *testing.T) {
	for _, tc := range []struct {
		target    string
		body      string
		available int64
	}{
		{"program", downloadBody, 0},
		{"shared", downloadBody, 1024},
		{"database", restartBody, 4095},
	} {
		t.Run(tc.target, func(t *testing.T) {
			u := &fakeUpdater{}
			h, call := testUpdate(t, u, "1.9.4")
			var logs bytes.Buffer
			h.logs = diagnostics.New(io.Discard, &logs)
			run := func(body string) updateStatus {
				t.Helper()
				if got := call(body, 202); got.Space != nil || got.Reason != "" || got.RequestID != "" {
					t.Fatalf("stale failure at start: %+v", got)
				}
				waitUpdate(t, h)
				return call("", 200)
			}
			run(checkBody)
			failure := &update.SpaceError{Target: tc.target, RequiredBytes: 4096, AvailableBytes: tc.available}
			wrapped := fmt.Errorf("/private/path: %w", failure)
			if tc.body == downloadBody {
				u.downloadErr = wrapped
			} else {
				run(downloadBody)
				u.restartErr = wrapped
			}
			got := run(tc.body)
			if got.State != "failed" || got.Reason != "space" || got.Space == nil || *got.Space != *failure || len(got.RequestID) != 16 {
				t.Fatalf("unexpected storage failure: %+v %+v", got, got.Space)
			}
			if !strings.Contains(logs.String(), `"reason":"space"`) || !strings.Contains(logs.String(), got.RequestID) ||
				strings.Contains(logs.String(), "/private/path") {
				t.Fatalf("unexpected diagnostics: %s", logs.String())
			}
			// 空间统计沿用更新接口的认证与来源校验. 轮询保留失败时的同一份快照.
			if denied := updateRequest(h, nil, "", nil); denied.Code != http.StatusUnauthorized || denied.Body.Len() != 0 {
				t.Fatal("anonymous update status", denied.Code, denied.Body.String())
			}
			c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
			if denied := updateRequest(h, c, "", func(header http.Header) { header.Set("Origin", "https://other.invalid") }); denied.Code != http.StatusForbidden || denied.Body.Len() != 0 {
				t.Fatal("cross-origin update status", denied.Code, denied.Body.String())
			}
			failure.AvailableBytes++
			status := updateRequest(h, c, "", nil)
			for _, field := range []string{`"target":"` + tc.target + `"`, `"requiredBytes":4096`, fmt.Sprintf(`"availableBytes":%d`, tc.available)} {
				if !strings.Contains(status.Body.String(), field) {
					t.Fatal("missing", field, status.Body.String())
				}
			}
			if !h.migration.TryLock() {
				t.Fatal("settings locked after failure")
			}
			h.migration.Unlock()
			lock, err := rebootlock.Reboot(activityPath)
			if err != nil {
				t.Fatal("reboot locked after failure", err)
			}
			lock.Close()
			call(restartBody, 409)
			u.downloadErr, u.restartErr = nil, nil
			for _, step := range []struct{ body, state string }{{checkBody, "available"}, {downloadBody, "ready"}, {restartBody, "restarting"}} {
				if got := run(step.body); got.State != step.state || got.Space != nil || got.Reason != "" || got.RequestID != "" {
					t.Fatal("retry", got)
				}
			}
		})
	}
}

func TestUpdateStorageFallback(t *testing.T) {
	for _, err := range []error{
		update.ErrStorage,
		&update.SpaceError{Target: "/private/path", RequiredBytes: 10, AvailableBytes: 1},
		&update.SpaceError{Target: "shared", RequiredBytes: 10, AvailableBytes: -1},
		&update.SpaceError{Target: "program", RequiredBytes: 10, AvailableBytes: 10},
	} {
		if reason, space := updateFailure(err); reason != "storage" || space != nil {
			t.Fatal(reason, space)
		}
	}
}
