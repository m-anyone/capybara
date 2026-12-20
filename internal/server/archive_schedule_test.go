package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/traffic"
)

func archiveReport(t *testing.T, h *api, c *http.Cookie) *archiveIssue {
	t.Helper()
	got := settingRequest(h, c, trafficPath+trafficQuery, "GET", "", nil)
	var data struct {
		traffic.Report
		Issue *archiveIssue `json:"archiveIssue"`
	}
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &data) != nil ||
		data.States[0] != "ready" || data.Totals[0].Upload != 12 {
		t.Fatalf("daily sample during schedule failure: %d %s", got.Code, got.Body)
	}
	return data.Issue
}

func TestArchiveScheduleBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		var logs bytes.Buffer
		h.logs = diagnostics.New(&logs, &logs)
		start := time.Now()
		var calls []int
		revision := openwrt.Revision("original")
		h.runtime.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
			if !apply || len(calls) > 0 && expected != revision {
				t.Errorf("unexpected check: apply=%t, expected=%q", apply, expected)
			}
			calls = append(calls, int(time.Since(start)/time.Second))
			if len(calls) < 7 {
				return openwrt.ArchiveSchedule{Reason: "apply", Revision: revision}, errors.New("private cron error")
			}
			return openwrt.ArchiveSchedule{}, nil
		}
		h.AdoptSystemConfig(t.Context())
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		if issue := archiveReport(t, h, c); issue == nil || !issue.Retrying || issue.Reason != "apply" || issue.Revision != revision {
			t.Fatal("missing failure", issue)
		}
		// 所有浏览器关闭时仍可自动恢复. 恢复后停止写入.
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if !slices.Equal(calls, []int{0, 5, 15, 35, 75, 135, 195}) {
			t.Fatalf("schedule times: %v", calls)
		}
		output := logs.String()
		if strings.Count(output, `"action":"traffic.schedule"`) != 2 ||
			!strings.Contains(output, `"reason":"archive_apply"`) || !strings.Contains(output, `"result":"recovered"`) ||
			strings.Contains(output, "private") {
			t.Fatal("unexpected schedule logs", output)
		}
		if h.setup.archive.issue != nil {
			t.Fatal("stale warning")
		}
	})
}

func TestArchiveScheduleReadOnlyProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		var calls atomic.Int32
		release := make(chan struct{})
		h.runtime.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
			call := calls.Add(1)
			if apply || expected != "" {
				t.Error("traffic query changed cron")
			}
			if call == 1 {
				<-release
				return openwrt.ArchiveSchedule{Reason: "absent", Revision: openwrt.Revision("missing")}, nil
			}
			<-ctx.Done()
			return openwrt.ArchiveSchedule{}, ctx.Err()
		}
		// 多个请求都能在慢速检查完成前获得统计. 检查完成后共享同一份结果.
		for range 4 {
			if archiveReport(t, h, c) != nil {
				t.Fatal("unexpected initial warning")
			}
		}
		close(release)
		synctest.Wait()
		if issue := archiveReport(t, h, c); calls.Load() != 1 || issue == nil || issue.Reason != "absent" || issue.Retrying {
			t.Fatal(calls.Load(), issue)
		}
		time.Sleep(time.Minute)
		archiveReport(t, h, c)
		synctest.Wait()
		h.WaitForSetup()
		if calls.Load() != 2 || h.setup.archive.probe != nil {
			t.Fatal("shutdown did not drain the check", calls.Load())
		}
	})
}

func TestArchiveScheduleRespectsChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		var calls atomic.Int32
		revision := openwrt.Revision("original")
		h.runtime.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
			call := calls.Add(1)
			if call == 1 {
				return openwrt.ArchiveSchedule{Reason: "apply", Revision: revision}, openwrt.ErrCronStopped
			}
			if expected != revision {
				t.Errorf("lost revision: %q", expected)
			}
			if call == 2 {
				return openwrt.ArchiveSchedule{Reason: "timeout", Revision: openwrt.Revision("unknown")}, context.DeadlineExceeded
			}
			return openwrt.ArchiveSchedule{Reason: "conflict", Revision: openwrt.Revision("edited")}, openwrt.ErrTrafficSetupChanged
		}
		h.AdoptSystemConfig(t.Context())
		// 独占操作期间延后重试. 管理员已改写的归档任务交由用户核对.
		h.activity.Lock()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		h.activity.Unlock()
		if calls.Load() != 1 {
			t.Fatal("overlapped exclusive change")
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if issue := h.setup.archive.issue; calls.Load() != 3 || issue == nil || issue.Retrying || issue.Reason != "conflict" {
			t.Fatal(calls.Load(), issue)
		}
	})
}
