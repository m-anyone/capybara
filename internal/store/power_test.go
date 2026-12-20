package store

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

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
