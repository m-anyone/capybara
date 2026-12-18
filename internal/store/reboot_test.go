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
		if err := old.SetSettings(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		cookie, _, err = old.Create(ctx, "", key)
		if err != nil {
			t.Fatal(err)
		}
	})
	db := openStore(t, path)
	var version int
	if err := db.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 4 {
		t.Fatalf("version: %d, %v", version, err)
	}
	if got, err := db.Settings(ctx); err != nil || got != cfg {
		t.Fatalf("settings after migration: %+v, %v", got, err)
	}
	checkSession(t, db, cookie, key, true)
	defaults := RebootPlan{Time: "04:00", Days: []int{1, 2, 3, 4, 5, 6, 7}}
	if got, err := db.RebootPlan(ctx); err != nil || !reflect.DeepEqual(got, defaults) {
		t.Fatalf("defaults: %+v, %v", got, err)
	}
}

func TestRebootPlanValidation(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	ctx := t.Context()
	for _, p := range []RebootPlan{
		{true, "", []int{1}}, {true, "4:00", []int{7}}, {true, "23:60", []int{3}},
		{true, "24:00", []int{4}}, {true, "01:02:03", []int{2}}, {false, "xx:yy", []int{1}},
		{true, "00:00", nil}, {true, "00:00", []int{0}}, {true, "00:00", []int{8}},
		{true, "00:00", []int{1, 7, 1}},
	} {
		if p.Valid() || db.SetRebootPlan(ctx, p) == nil {
			t.Errorf("accepted invalid reboot plan: %+v", p)
		}
	}
	for _, at := range []string{"00:00", "23:59"} {
		p := RebootPlan{true, at, []int{7, 1, 3}}
		if err := db.SetRebootPlan(ctx, p); err != nil {
			t.Fatal(err)
		}
		p.Days = []int{1, 3, 7}
		if got, err := db.RebootPlan(ctx); err != nil || !reflect.DeepEqual(got, p) {
			t.Fatalf("round trip: %+v, %v", got, err)
		}
	}
}

func TestClaimReboot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	ctx := t.Context()
	db := openStore(t, path)
	// 当地周一凌晨, UTC 仍是周日. 配置时间戳按 UTC 保存.
	monday := time.Date(2026, 1, 5, 0, 30, 0, 0, time.FixedZone("UTC+8", 8*3600))
	db.now = func() time.Time { return monday.UTC() }
	claim := func(local time.Time, want bool) {
		t.Helper()
		if got, err := db.ClaimReboot(ctx, local); err != nil || got != want {
			t.Fatalf("%v: got %t, %v, want %t", local, got, err, want)
		}
	}
	p := RebootPlan{true, "00:30", []int{1, 7}}
	if err := db.SetRebootPlan(ctx, p); err != nil {
		t.Fatal(err)
	}
	claim(monday.Add(59*time.Second), false)
	claim(monday.AddDate(0, 0, 1), false)
	sunday := monday.AddDate(0, 0, 6)
	claim(sunday.Add(-time.Minute), false)
	claim(sunday, true)
	claim(sunday.Add(time.Second), false)
	db = openStore(t, path)
	claim(sunday, false)
	claim(sunday.Add(time.Hour).In(time.FixedZone("UTC+7", 7*3600)), false)
	claim(sunday.AddDate(0, 0, 1), true)
	claim(sunday, false)
	p.Enabled = false
	if err := db.SetRebootPlan(ctx, p); err != nil {
		t.Fatal(err)
	}
	claim(monday.AddDate(0, 0, 14), false)
}

func TestConcurrentRebootClaim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	stores := []*Store{openStore(t, path), openStore(t, path)}
	ctx := t.Context()
	due := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	stores[0].now = func() time.Time { return due.Add(-time.Second) }
	if err := stores[0].SetRebootPlan(ctx, RebootPlan{true, "00:00", []int{1}}); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan bool, 8)
	for i := range cap(results) {
		go func() {
			<-start
			claimed, err := stores[i%2].ClaimReboot(ctx, due)
			if err != nil {
				t.Error(err)
			}
			results <- claimed
		}()
	}
	close(start)
	count := 0
	for range cap(results) {
		if <-results {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d claims, want 1", count)
	}
}
