package store

import (
	"errors"
	"path/filepath"
	"testing"
)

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
