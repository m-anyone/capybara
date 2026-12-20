package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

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

func (r *fakeRouter) MigrateRebootPlan(ctx context.Context, p store.RebootPlan) error {
	if r.plan.Time != "" {
		return nil
	}
	return r.SetRebootPlan(ctx, store.DefaultRebootPlan(), p)
}

func (r *fakeRouter) RefreshDeviceLimits(context.Context) error {
	r.limitMigrations++
	return r.failure
}

// 模拟 v5 在首次服务启动前留下的旧版计划, 覆盖崩溃后再次交接的路径.
func pendingFixture(t *testing.T, r *fakeRouter) *api {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data", "migration.db")
	db := openDatabase(t, path)
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.Exec("INSERT INTO pending_cron(enabled,at_time,days) VALUES (1,'05:07',65)"); err != nil {
		t.Fatal(err)
	}
	return New(r, fstest.MapFS{}, db).(*api)
}

func TestAdoptSystemConfig(t *testing.T) {
	ctx := t.Context()
	r := &fakeRouter{cronErr: openwrt.ErrCronStopped}
	a := pendingFixture(t, r)
	defer a.WaitForSetup()
	a.AdoptSystemConfig(ctx)
	want := store.RebootPlan{Enabled: true, Time: "05:07", Days: []int{1, 7}}
	if r.limitMigrations != 1 || r.plan.Time != "" {
		t.Fatal("independent migration failed")
	}
	if p, issue, err := a.readRebootPlan(ctx); err != nil || issue != "pending" || !reflect.DeepEqual(p, want) {
		t.Fatal("missing pending plan", p, issue, err)
	}
	if p, err := a.db.LegacyRebootPlan(ctx); err != nil || p == nil {
		t.Fatal("failed cron migration lost data")
	}
	r.failure, r.cronErr = errors.New("limits unavailable"), nil
	a.AdoptSystemConfig(ctx)
	if !reflect.DeepEqual(r.plan, want) || r.limitMigrations != 2 {
		t.Fatal("retry did not migrate", r.plan)
	}
	if p, err := a.db.LegacyRebootPlan(ctx); err != nil || p != nil {
		t.Fatal("migration left a second schedule")
	}
	r.plan.Time = "11:00"
	a.AdoptSystemConfig(ctx)
	if r.plan.Time != "11:00" || r.writes != 2 {
		t.Fatal("overrode cron")
	}
}

func TestPendingPlanRepairedBySave(t *testing.T) {
	r := &fakeRouter{cronErr: openwrt.ErrCronStopped}
	a := pendingFixture(t, r)
	a.AdoptSystemConfig(t.Context())
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if w := planRequest(a, c, "GET", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"cronIssue":"pending"`) {
		t.Fatal(w.Code)
	}
	r.cronErr = nil
	if w := planRequest(a, c, "PUT", planBody, nil); w.Code != 412 || a.pendingPlan.Load() == nil {
		t.Fatalf("stale edit during migration: %d", w.Code)
	}
	body := planChange(`{"time":"05:07","days":[1,7],"enabled":true}`, enabledPlanJSON)
	if w := planRequest(a, c, "PUT", body, nil); w.Code != 200 || strings.Contains(w.Body.String(), "pending") {
		t.Fatal(w.Code)
	}
	if p, err := a.db.LegacyRebootPlan(t.Context()); p != nil || err != nil {
		t.Fatal("old plan still pending")
	}
}

func TestPendingPlanRespectsNewPausedSchedule(t *testing.T) {
	r := &fakeRouter{cronErr: openwrt.ErrCronStopped}
	a := pendingFixture(t, r)
	a.AdoptSystemConfig(t.Context())
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	// 旧计划待迁移期间, 管理员另外保存了一个停用的计划.
	paused := store.RebootPlan{Time: "01:20", Days: []int{4}}
	r.plan, r.cronErr = paused, nil
	body := planChange(`{"time":"05:07","days":[1,7],"enabled":true}`, enabledPlanJSON)
	if w := planRequest(a, c, "PUT", body, nil); w.Code != 412 || !r.plan.Equal(paused) || a.pendingPlan.Load() == nil {
		t.Fatalf("stale migration: %d, plan=%+v", w.Code, r.plan)
	}
	if got, issue, err := a.readRebootPlan(t.Context()); err != nil || issue != "" || !got.Equal(paused) {
		t.Fatalf("latest plan: %+v, issue=%s, err=%v", got, issue, err)
	}
	body = planChange(`{"time":"01:20","days":[4],"enabled":false}`, enabledPlanJSON)
	if w := planRequest(a, c, "PUT", body, nil); w.Code != 200 || a.pendingPlan.Load() != nil {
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
		{openwrt.ErrCronPending, "pending", http.StatusServiceUnavailable},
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
