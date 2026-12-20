package server

import (
	"bytes"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 模拟落盘的快照和 OpenWrt 实际状态. 允许分别改变进度和系统值, 覆盖写入前后的中断.
func interruptedImport(t *testing.T, step int) (*api, *fakeRouter, backupConfig) {
	t.Helper()
	ctx := t.Context()
	r := &fakeRouter{hostname: "old-device", zone: "UTC", plan: store.DefaultRebootPlan(),
		hosts: []openwrt.Host{{Name: "original.lan", IP: "192.168.1.2"}}}
	a := newHandler(t, r).(*api)
	before, err := a.snapshot(ctx, r.zone)
	if err != nil {
		t.Fatal(err)
	}
	target, err := parseBackup([]byte(backupV1))
	if err != nil {
		t.Fatal(err)
	}
	target.App.RebootPlan.Enabled = true
	target.App.RebootPlan.Days = []int{7, 1}
	old, err := before.system().snapshot()
	if err != nil {
		t.Fatal(err)
	}
	next, err := target.system().snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.db.BeginConfigImport(ctx, old, next); err != nil {
		t.Fatal(err)
	}
	if err := a.db.SetConfigImportPending(ctx, (1<<step)-1); err != nil {
		t.Fatal(err)
	}
	r.hosts, r.hostname, r.zone, r.plan = target.Hosts, target.Hostname, target.Timezone, target.App.RebootPlan
	r.plan.Days = []int{1, 7}
	return a, r, before.backupConfig
}

func TestImportRecoveryProtectsExternalChanges(t *testing.T) {
	a, r, before := interruptedImport(t, 4)
	r.hosts = []openwrt.Host{{Name: "external.lan", IP: "192.168.1.3"}}
	r.hostname = "ssh-name"
	r.plan.Time = "23:45"
	var log bytes.Buffer
	a.logs = diagnostics.New(&log, &log)
	a.AdoptSystemConfig(t.Context())
	if r.hostname != "ssh-name" || r.hosts[0].Name != "external.lan" || r.plan.Time != "23:45" ||
		r.zone != before.Timezone || r.writes != 1 {
		t.Fatalf("unexpected system writes: %+v", r)
	}
	for _, action := range []string{"system.rollback_hosts", "system.rollback_hostname", "system.rollback_plan"} {
		if !strings.Contains(log.String(), action) {
			t.Fatalf("missing conflict for %s: %s", action, log.String())
		}
	}
	if strings.Count(log.String(), "conflict") != 3 || strings.Contains(log.String(), "external.lan") ||
		strings.Contains(log.String(), "ssh-name") || strings.Contains(log.String(), "客厅") {
		t.Fatalf("unexpected log: %s", log.String())
	}
	if row, err := a.db.PendingConfigImport(t.Context()); err != nil || row != nil {
		t.Fatalf("unresolved conflict: %v", err)
	}
}

func TestImportRecoveryRespectsProgress(t *testing.T) {
	a, r, before := interruptedImport(t, 2)
	// 设备名写入前即中断. 时区和计划由用户改成与目标相同的值.
	r.hostname = before.Hostname
	a.AdoptSystemConfig(t.Context())
	if r.writes != 1 || !reflect.DeepEqual(r.hosts, before.Hosts) || r.zone != "Asia/Shanghai" || !r.plan.Enabled {
		t.Fatalf("touched unattempted fields: %+v", r)
	}
}

func TestImportRecoveryRetriesBeforeNextImport(t *testing.T) {
	ctx := t.Context()
	a, r, before := interruptedImport(t, 4)
	defer a.WaitForSetup()
	r.zoneErr = errors.New("system is busy")
	a.AdoptSystemConfig(ctx)
	if row, err := a.db.PendingConfigImport(ctx); err != nil || row == nil || row.Pending != 1<<2 ||
		r.hostname != before.Hostname || !reflect.DeepEqual(r.hosts, before.Hosts) || !r.plan.Equal(before.App.RebootPlan) {
		t.Fatalf("recovery stopped early: row=%v, err=%v", row != nil, err)
	}
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if w := configRequest(a, c, "PUT", backupV1, withPreview(strings.Repeat("a", 32))); w.Code != 503 || w.Header().Get("X-Capybara-Import-Pending") != "1" {
		t.Fatalf("replaced unresolved import: %d", w.Code)
	}
	// 管理员对已恢复的设备名和计划做出与导入目标相同的修改. 重试只处理时区.
	r.hostname = "Office-Router"
	r.plan.Enabled, r.plan.Days = true, []int{1, 7}
	r.zoneErr = nil
	if err := a.recoverConfigImport(ctx); err != nil || r.zone != before.Timezone || !r.plan.Enabled || r.hostname != "Office-Router" {
		t.Fatalf("retry: %+v, %v", r, err)
	}
	if w := confirmedImport(t, a, c, backupV1); w.Code != 204 {
		t.Fatalf("new import after retry: %d", w.Code)
	}
	if row, err := a.db.PendingConfigImport(ctx); err != nil || row != nil {
		t.Fatalf("pending after success: %v", err)
	}
}

func TestImportFinalCommitFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db := openDatabase(t, path)
	r := &fakeRouter{zone: "UTC", hostname: "before", plan: store.DefaultRebootPlan()}
	a := New(r, fstest.MapFS{}, db).(*api)
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// SQLite 在写入最后一条备注时失败, 前面四个系统步骤均已完成.
	if _, err := conn.Exec("CREATE TRIGGER fail_note BEFORE INSERT ON device_notes BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
		t.Fatal(err)
	}
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	w := confirmedImport(t, a, c, backupV1)
	if w.Code != 503 || r.writes != 8 || len(r.hosts) != 0 || r.zone != "UTC" ||
		r.hostname != "before" || !r.plan.Equal(store.DefaultRebootPlan()) {
		t.Fatalf("failed final commit: %d, router=%+v", w.Code, r)
	}
	if row, err := db.PendingConfigImport(t.Context()); err != nil || row != nil {
		t.Fatalf("pending after rollback: %v", err)
	}
}
