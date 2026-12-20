package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func (r *fakeRouter) RebootPlan(context.Context) (store.RebootPlan, error) {
	if r.plan.Time == "" {
		return store.DefaultRebootPlan(), nil
	}
	return r.plan, r.cronErr
}

func (r *fakeRouter) SetRebootPlan(ctx context.Context, expected, p store.RebootPlan) error {
	current, _ := r.RebootPlan(ctx)
	if r.cronErr == nil && current.Equal(p) {
		return nil
	}
	if !current.Equal(expected) {
		return openwrt.ErrRebootPlanChanged
	}
	r.writes++
	if r.cronErr != nil {
		return r.cronErr
	}
	p.Days = slices.Sorted(slices.Values(p.Days))
	r.plan = p
	return nil
}

func (r *fakeRouter) RefreshDeviceLimits(context.Context) error {
	r.limitMigrations++
	return r.failure
}

func TestAdoptSystemConfig(t *testing.T) {
	// 系统服务启动时保留已有计划, 无论 cron 是否正在运行.
	plan := store.RebootPlan{Enabled: true, Time: "05:07", Days: []int{1, 7}}
	r := &fakeRouter{plan: plan, cronErr: openwrt.ErrCronStopped}
	a := newHandler(t, r).(*api)
	defer a.WaitForSetup()
	a.AdoptSystemConfig(t.Context())
	if r.limitMigrations != 1 || !r.plan.Equal(plan) || r.writes != 0 {
		t.Fatalf("startup changed cron or skipped limits: %+v", r)
	}
	if got, issue, err := a.readRebootPlan(t.Context()); err != nil || issue != "stopped" || !got.Equal(plan) {
		t.Fatalf("stopped plan: %+v, issue=%s, err=%v", got, issue, err)
	}
}

func TestRebootPlanRespectsNewPausedSchedule(t *testing.T) {
	paused := store.RebootPlan{Time: "01:20", Days: []int{4}}
	r := &fakeRouter{plan: paused}
	a := newHandler(t, r).(*api)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if w := planRequest(a, c, "PUT", planBody, nil); w.Code != 412 || !r.plan.Equal(paused) || r.writes != 0 {
		t.Fatalf("stale edit: %d, plan=%+v", w.Code, r.plan)
	}
	if got, issue, err := a.readRebootPlan(t.Context()); err != nil || issue != "" || !got.Equal(paused) {
		t.Fatalf("latest plan: %+v, issue=%s, err=%v", got, issue, err)
	}
	body := planChange(`{"time":"01:20","days":[4],"enabled":false}`, enabledPlanJSON)
	if w := planRequest(a, c, "PUT", body, nil); w.Code != 200 || r.writes != 1 {
		t.Fatalf("confirmed update: %d, plan=%+v", w.Code, r.plan)
	}
}

func TestSystemPlanIsSourceOfTruth(t *testing.T) {
	r := &fakeRouter{zone: "UTC", plan: store.RebootPlan{Enabled: true, Time: "03:00", Days: []int{7}}}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		err   error
		issue string
		code  int
	}{
		{openwrt.ErrCronStopped, "stopped", http.StatusServiceUnavailable},
		{openwrt.ErrCronMissing, "missing", http.StatusFailedDependency},
		{openwrt.ErrCronConflict, "", http.StatusConflict},
		{openwrt.ErrCronRollback, "", http.StatusInternalServerError},
	} {
		r.cronErr = tc.err
		w := planRequest(h, c, "GET", "", nil)
		if tc.issue != "" {
			var plan struct {
				CronIssue string `json:"cronIssue"`
				Time      string
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &plan) != nil || plan.CronIssue != tc.issue || plan.Time != r.plan.Time {
				t.Fatal("unavailable cron", w.Code, plan)
			}
			export := configRequest(h, c, "GET", "", nil)
			if export.Code != 200 || !strings.Contains(export.Body.String(), `"time":"03:00"`) {
				t.Fatal("omitted stored plan")
			}
		} else if w.Code != tc.code {
			t.Fatal("cron error", w.Code)
		}
		body := planChange(`{"time":"03:00","days":[7],"enabled":true}`, enabledPlanJSON)
		if w := planRequest(h, c, "PUT", body, nil); w.Code != tc.code {
			t.Fatal("write error", w.Code)
		}
	}
	r.cronErr = nil
	r.plan.Time = "05:45"
	if w := planRequest(h, c, "GET", "", nil); !strings.Contains(w.Body.String(), `"time":"05:45"`) {
		t.Fatal("stale cron read")
	}
}
