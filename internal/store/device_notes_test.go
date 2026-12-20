package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMigrateDevices(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "capybara.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(schema + rebootSchema + powerSchema); err != nil {
		t.Fatal(err)
	}
	// 构造有会话, 重启计划和关机历史的 v3 数据库.
	old := &Store{db: raw, now: time.Now}
	key := [32]byte{7}
	token, _, err := old.Create(ctx, "", key)
	if err != nil {
		t.Fatal(err)
	}
	plan := RebootPlan{Enabled: true, Time: "09:00", Days: []int{1}}
	seedLegacyPlan(t, raw, plan)
	start := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	if err := old.RecordShutdown(ctx, "a", start, start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db := openStore(t, path)
	checkSession(t, db, token, key, true)
	if got, err := db.LegacyRebootPlan(ctx); err != nil || !reflect.DeepEqual(got, &plan) {
		t.Fatalf("plan: %v, %v", got, err)
	}
	if got, err := db.PowerHistory(ctx, "b"); err != nil || len(got) != 1 || !got[0].Started.Equal(start) {
		t.Fatalf("history: %v, %v", got, err)
	}
	if got, err := db.DeviceNotes(ctx, []string{"02:11:22:33:44:55"}); err != nil || len(got) != 0 {
		t.Fatalf("notes: %v, %v", got, err)
	}
}

func TestDeviceNotes(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db := openStore(t, path)
	const mac = "02:11:22:33:44:55"
	const other = "02:11:22:33:44:56"
	for _, row := range [][3]string{{other, "", "离线"}, {mac, "", "旧备注"}, {mac, "旧备注", "手机🙂"}, {mac, "旧备注", "手机🙂"}} {
		if err := db.SetDeviceNote(ctx, row[0], row[1], row[2]); err != nil {
			t.Fatal(err)
		}
	}
	db = openStore(t, path)
	if got, err := db.DeviceNotes(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v, %v", got, err)
	}
	if got, err := db.DeviceNotes(ctx, []string{mac}); err != nil || len(got) != 1 || got[mac] != "手机🙂" {
		t.Fatalf("lookup: %v, %v", got, err)
	}
	if err := db.SetDeviceNote(ctx, mac, "手机🙂", ""); err != nil {
		t.Fatal(err)
	}
	if got, err := db.DeviceNotes(ctx, []string{mac, other}); err != nil || len(got) != 1 || got[other] != "离线" {
		t.Fatalf("delete: %v, %v", got, err)
	}
}

func TestDeviceNoteConcurrentEdits(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	first, second := openStore(t, path), openStore(t, path)
	const mac = "02:11:22:33:44:55"
	// 两个独立的 SQLite 连接同时编辑同一 MAC, 后提交的一方应收到先提交的值.
	start := make(chan struct{})
	results := make(chan error, 2)
	for db, note := range map[*Store]string{first: "手机", second: "平板"} {
		go func() {
			<-start
			results <- db.SetDeviceNote(ctx, mac, "", note)
		}()
	}
	close(start)
	ok, rejected := <-results, <-results
	if rejected == nil {
		ok, rejected = rejected, ok
	}
	var conflict *DeviceNoteConflict
	if ok != nil || !errors.As(rejected, &conflict) {
		t.Fatalf("unexpected writes: %v, %v", ok, rejected)
	}
	notes, err := second.DeviceNotes(ctx, []string{mac})
	if err != nil || notes[mac] == "" || notes[mac] != conflict.Current {
		t.Fatalf("notes=%v, conflict=%q, err=%v", notes, conflict.Current, err)
	}
}
