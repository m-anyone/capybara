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

func (r *fakeRouter) SetRebootPlan(_ context.Context, p store.RebootPlan) error {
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
	return r.SetRebootPlan(ctx, p)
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
	if w := planRequest(a, c, "PUT", planBody, nil); w.Code != 200 || strings.Contains(w.Body.String(), "pending") {
		t.Fatal(w.Code)
	}
	if p, err := a.db.LegacyRebootPlan(t.Context()); p != nil || err != nil {
		t.Fatal("old plan still pending")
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
		if w := planRequest(h, c, "PUT", planBody, nil); w.Code != tc.code {
			t.Fatal("write error", w.Code)
		}
	}
	r.cronErr = nil
	r.plan.Time = "05:45"
	if w := planRequest(h, c, "GET", "", nil); !strings.Contains(w.Body.String(), `"time":"05:45"`) {
		t.Fatal("stale cron read")
	}
}
