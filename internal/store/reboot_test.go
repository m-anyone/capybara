package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMigrateRebootPlan(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	path := filepath.Join(dir, "capybara.db")
	cfg := Settings{SessionTTL: time.Hour, MaxSessions: 4}
	key := [32]byte{1}
	var cookie string

	// 用旧版表结构创建带配置和会话的数据库, 再通过 Open 执行实际迁移.
	t.Run("version1", func(t *testing.T) {
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		if _, err := raw.Exec(schema); err != nil {
			t.Fatal(err)
		}
		old := &Store{db: raw, now: time.Now}
		if _, err := raw.Exec("UPDATE settings SET session_ttl_seconds=3600, max_sessions=4 WHERE id=1"); err != nil {
			t.Fatal(err)
		}
		cookie, _, err = old.Create(ctx, "", key)
		if err != nil {
			t.Fatal(err)
		}
	})
	db := openStore(t, path)
	var version int
	if err := db.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 6 {
		t.Fatalf("version: %d, %v", version, err)
	}
	if got, err := db.Port(ctx); err != nil || got != DefaultPort {
		t.Fatalf("port after migration: %d, %v", got, err)
	}
	if got, err := db.Settings(ctx); err != nil || got != cfg {
		t.Fatalf("settings after migration: %+v, %v", got, err)
	}
	checkSession(t, db, cookie, key, true)
	if got, err := db.LegacyRebootPlan(ctx); err != nil || got != nil {
		t.Fatalf("unexpected pending plan: %+v, %v", got, err)
	}
}

func TestRebootPlanValidation(t *testing.T) {
	defaults := RebootPlan{Time: "04:00", Days: []int{1, 2, 3, 4, 5, 6, 7}}
	if got := DefaultRebootPlan(); !reflect.DeepEqual(got, defaults) {
		t.Fatalf("defaults: %+v", got)
	}
	for _, p := range []RebootPlan{
		{true, "", []int{1}}, {true, "4:00", []int{7}}, {true, "23:60", []int{3}},
		{true, "24:00", []int{4}}, {true, "01:02:03", []int{2}}, {false, "xx:yy", []int{1}},
		{true, "00:00", nil}, {true, "00:00", []int{0}}, {true, "00:00", []int{8}},
		{true, "00:00", []int{1, 7, 1}},
	} {
		if p.Valid() {
			t.Errorf("accepted invalid reboot plan: %+v", p)
		}
	}
	for _, at := range []string{"00:00", "23:59"} {
		p := RebootPlan{true, at, []int{7, 1, 3}}
		if !p.Valid() {
			t.Errorf("rejected valid reboot plan: %+v", p)
		}
	}
}

// 直接写入 v2 到 v4 的旧表, 同时模拟设备曾执行过一次重启.
func seedLegacyPlan(t *testing.T, db *sql.DB, p RebootPlan) {
	t.Helper()
	_, err := db.Exec(`UPDATE reboot_plan
		SET enabled=?, at_time=?, days=?, saved_at=1, last_local_minute='2026-01-03 04:00' WHERE id=1`,
		p.Enabled, p.Time, p.dayMask())
	if err != nil {
		t.Fatal(err)
	}
}

func version4Database(t *testing.T, p RebootPlan) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data", "test.db")
	if err := prepareFile(path); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(schema + rebootSchema + powerSchema + deviceNotesSchema); err != nil {
		t.Fatal(err)
	}
	seedLegacyPlan(t, raw, p)
	if _, err := raw.Exec("INSERT INTO device_notes(mac,note) VALUES ('02:11:22:33:44:55','家用')"); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPendingCronMigration(t *testing.T) {
	for _, tc := range []struct {
		name    string
		plan    RebootPlan
		pending bool
	}{
		{"default", DefaultRebootPlan(), false},
		{"enabled", RebootPlan{true, "04:00", []int{1, 2, 3, 4, 5, 6, 7}}, true},
		{"weekly", RebootPlan{true, "23:09", []int{1, 3, 7}}, true},
		{"disabled custom time", RebootPlan{false, "06:15", []int{1, 2, 3, 4, 5, 6, 7}}, true},
		{"disabled custom days", RebootPlan{false, "04:00", []int{7}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := version4Database(t, tc.plan)
			ctx := t.Context()
			db := openStore(t, path)
			var old int
			if err := db.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='reboot_plan'").Scan(&old); err != nil || old != 0 {
				t.Fatalf("legacy table count %d, %v", old, err)
			}
			var want *RebootPlan
			if tc.pending {
				want = &tc.plan
			}
			// 模拟 cron 写入失败后进程退出, 下一次打开应仍能迁移.
			for i := 0; i < 2; i++ {
				got, err := db.LegacyRebootPlan(ctx)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("pending plan: %+v, %v, want %+v", got, err, want)
				}
				cfg := snapshot(t, db)
				if !reflect.DeepEqual(cfg.RebootPlan, DefaultRebootPlan()) || len(cfg.DeviceNotes) != 1 || cfg.DeviceNotes[0].Note != "家用" {
					t.Fatalf("unexpected export: %+v", cfg)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				db = openStore(t, path)
			}
			for range 2 {
				if err := db.ClearLegacyRebootPlan(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := openStore(t, path).LegacyRebootPlan(ctx); err != nil || got != nil {
				t.Fatalf("plan reappeared: %+v, %v", got, err)
			}
		})
	}
}
