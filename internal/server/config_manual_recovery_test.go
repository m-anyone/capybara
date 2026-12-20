package server

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func TestManualSaveAfterImportCleanupFailure(t *testing.T) {
	enabled := strings.Replace(defaultPlanJSON, "false", "true", 1)
	for _, tc := range []struct {
		path, body string
		step       int
		change     func(*backupConfig)
	}{
		{hostnamePath, newName, importHostnameStep, func(c *backupConfig) { c.Hostname = "capybara-2" }},
		{zonePath, zoneBody, importTimezoneStep, func(c *backupConfig) { c.Timezone = "Asia/Shanghai" }},
		{hostsPath, hostPayload(`[{"name":"office.lan","ip":"192.168.1.2"}]`, emptyHostsRevision), importHostsStep,
			func(c *backupConfig) { c.Hosts = []openwrt.Host{{Name: "office.lan", IP: "192.168.1.2"}} }},
		{"/api/session/reboot-plan", planChange(enabled, defaultPlanJSON), importPlanStep,
			func(c *backupConfig) { c.App.RebootPlan.Enabled = false }},
	} {
		t.Run(filepath.Base(tc.path), func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "data", "capybara.db")
			r := &fakeRouter{hostname: "test-router", zone: "UTC", plan: store.DefaultRebootPlan()}
			r.plan.Enabled = true
			h := New(r, fstest.MapFS{}, openDatabase(t, path)).(*api)
			c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
			export := configRequest(h, c, "GET", "", nil)
			before, err := parseBackup(export.Body.Bytes())
			if err != nil || export.Code != 200 {
				t.Fatalf("export: %d, %v", export.Code, err)
			}
			target := before
			tc.change(&target)
			data, err := json.Marshal(target)
			if err != nil {
				t.Fatal(err)
			}
			check := func(want backupConfig, writes int) {
				t.Helper()
				if r.writes != writes || r.hostname != want.Hostname || r.hostnameState().Configured != want.Hostname ||
					r.zone != want.Timezone || !slices.Equal(r.hosts, want.Hosts) || !r.plan.Equal(want.App.RebootPlan) {
					t.Fatalf("unexpected router state: %+v", r)
				}
			}

			// 模拟导入提交和回滚收尾均清理失败. 系统已还原, SQLite 中仍有这一项的恢复标记.
			conn, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if _, err := conn.Exec(`CREATE TRIGGER fail_cleanup BEFORE DELETE ON config_import_step
				BEGIN SELECT RAISE(ABORT, 'cleanup failed'); END`); err != nil {
				t.Fatal(err)
			}
			if w := confirmedImport(t, h, c, string(data)); w.Code != 503 || w.Header().Get("X-Capybara-Import-Pending") != "1" {
				t.Fatalf("import: %d", w.Code)
			}
			check(before, 2)
			if row, err := h.db.PendingConfigImport(ctx); err != nil || row == nil || row.Pending != 1<<tc.step {
				t.Fatalf("missing pending step %d: %v", tc.step, err)
			}
			w := settingRequest(h, c, tc.path, "PUT", tc.body, nil)
			if w.Code != 503 || w.Header().Get("X-Capybara-Import-Pending") != "1" {
				t.Fatalf("save during cleanup failure: %d, %v", w.Code, w.Header())
			}
			check(before, 2)

			// 故障解除后手动保存与导入目标相同的值. 重新打开数据库并执行启动恢复, 验证新值持久生效.
			if _, err := conn.Exec("DROP TRIGGER fail_cleanup"); err != nil {
				t.Fatal(err)
			}
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
			if w := settingRequest(h, c, tc.path, "PUT", tc.body, nil); w.Code != 200 {
				t.Fatalf("retry: %d", w.Code)
			}
			check(target, 3)
			if row, err := h.db.PendingConfigImport(ctx); err != nil || row != nil {
				t.Fatalf("pending import after retry: %v, err=%v", row != nil, err)
			}
			h.WaitForSetup()
			if err := h.db.Close(); err != nil {
				t.Fatal(err)
			}
			restarted := New(r, fstest.MapFS{}, openDatabase(t, path))
			restarted.AdoptSystemConfig(ctx)
			restarted.WaitForSetup()
			check(target, 3)
		})
	}
}
