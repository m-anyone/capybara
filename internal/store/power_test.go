package store

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func TestMigratePowerHistory(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "capybara.db")
	want := RebootPlan{Enabled: true, Time: "12:10", Days: []int{2, 5}}
	// v2 升级保留已启用的计划及现有会话.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(schema + rebootSchema); err != nil {
		t.Fatal(err)
	}
	old := &Store{db: raw, now: time.Now}
	if err := old.SetRebootPlan(ctx, want); err != nil {
		t.Fatal(err)
	}
	key := [32]byte{7}
	token, _, err := old.Create(ctx, "", key)
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db := openStore(t, path)
	checkSession(t, db, token, key, true)
	if got, err := db.RebootPlan(ctx); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("plan: %+v, %v", got, err)
	}
	if history, err := db.PowerHistory(ctx, "current"); err != nil || history == nil || len(history) != 0 {
		t.Fatalf("history: %+v, %v", history, err)
	}
}

func TestPowerHistoryReadOnly(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db := openStore(t, path)
	start := time.Date(2026, 1, 5, 8, 0, 0, 0, time.FixedZone("east", 8*3600))
	end := start.Add(2 * time.Hour).In(time.FixedZone("other", -5*3600))
	if err := db.RecordShutdown(ctx, "a", start, end); err != nil {
		t.Fatal(err)
	}
	db = openStore(t, path)
	if err := db.RecordShutdown(ctx, "a", start.Add(-time.Hour), end.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// 使用 SQLite 的只读模式验证查询与清理相互独立, 同一 boot ID 由实时信息覆盖.
	if _, err := db.db.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if got, err := db.PowerHistory(ctx, "a"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("current cycle in history: %v, %v", got, err)
	}
	history, err := db.PowerHistory(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"started":"2026-01-05T08:00:00+08:00","stopped":"2026-01-04T21:00:00-05:00","current":false}]`
	if got, err := json.Marshal(history); err != nil || string(got) != want {
		t.Fatalf("history: %s, %v", got, err)
	}
}

func TestPowerRetention(t *testing.T) {
	ctx := t.Context()
	db := openStore(t, filepath.Join(t.TempDir(), "data", "capybara.db"))
	// 模拟设备时钟倒退, 确认展示和清理都遵循写入次序.
	first := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	for i := range 13 {
		start := first.Add(-time.Duration(i) * time.Hour)
		if err := db.RecordShutdown(ctx, strconv.Itoa(i), start, start.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.db.QueryRow("SELECT count(*) FROM power_cycles").Scan(&count); err != nil || count != 9 {
		t.Fatalf("database row count: %d, %v", count, err)
	}
	history, err := db.PowerHistory(ctx, "current")
	if err != nil || len(history) != 9 {
		t.Fatalf("history: %v, %v", history, err)
	}
	for i, cycle := range history {
		want := first.Add(-time.Duration(12-i) * time.Hour)
		if !cycle.Started.Equal(want) || cycle.Current || cycle.Stopped == nil || !cycle.Stopped.Equal(want.Add(time.Minute)) {
			t.Fatalf("cycle %d: %+v", i, cycle)
		}
	}
}
