package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func checkMigrationVersion(t *testing.T, q queryer, want int) {
	t.Helper()
	var version int
	if err := q.QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version); err != nil || version != want {
		t.Fatalf("version: %d, %v, want %d", version, err, want)
	}
}

func TestMigrationAbortAndRetry(t *testing.T) {
	path := version4Database(t, DefaultRebootPlan())
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(migrateCronSchema + portSchema); err != nil {
		t.Fatal(err)
	}
	old := &Store{db: raw, now: time.Now}
	if err := old.SetPort(t.Context(), 9100); err != nil {
		t.Fatal(err)
	}
	key := [32]byte{7}
	id, _, err := old.Create(t.Context(), "", key)
	if err != nil {
		t.Fatal(err)
	}

	// 模拟候选服务在核验管理端口后退出. 下次启动时, 原版本可以继续读写.
	m, err := Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	checkMigrationVersion(t, m.tx, 8)
	if port, err := m.Port(); err != nil || port != 9100 {
		t.Fatalf("port during trial: %d, %v", port, err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	checkMigrationVersion(t, raw, 6)
	var count int
	if err := raw.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='traffic_resets'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("traffic_resets after aborted migration: %d, %v", count, err)
	}
	checkSession(t, old, id, key, true)
	if err := old.SetPort(t.Context(), 9080); err != nil {
		t.Fatal(err)
	}

	// 第二次完成切换. 延迟关闭迁移对象后, 新版服务继续使用同一连接和最新配置.
	next, err := Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	db, err := next.Commit()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
	checkMigrationVersion(t, raw, 8)
	checkSession(t, db, id, key, true)
	if cfg := snapshot(t, db); cfg.Port != 9080 || len(cfg.DeviceNotes) != 1 || cfg.DeviceNotes[0].Note != "家用" {
		t.Fatalf("settings after retry: %+v", cfg)
	}
}

func TestMigrationSettingsCheck(t *testing.T) {
	path := version4Database(t, DefaultRebootPlan())
	m, err := Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	// v4 的端口列在本次迁移中新增, 启动检查从事务内读取默认值.
	if port, err := m.Port(); err != nil || port != DefaultPort {
		t.Fatalf("new port column: %d, %v", port, err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec("DELETE FROM settings"); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(path); !errors.Is(err, sql.ErrNoRows) {
		if db != nil {
			db.Close()
		}
		t.Fatalf("missing settings: %v", err)
	}
	checkMigrationVersion(t, raw, 4)
}
