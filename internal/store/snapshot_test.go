package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func saveSnapshot(ctx context.Context, db *Store, path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	return db.Snapshot(ctx, file)
}

func TestUpgradeSnapshot(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "private", "service.db")
	db := openStore(t, dbPath)
	if err := db.SetPort(t.Context(), 9020); err != nil {
		t.Fatal(err)
	}
	const mac = "02:11:22:33:44:55"
	if _, err := db.SetDeviceAlias(t.Context(), mac, "", "书房电脑"); err != nil {
		t.Fatal(err)
	}
	var account [32]byte
	id, _, err := db.Create(t.Context(), "", account)
	if err != nil {
		t.Fatal(err)
	}
	path := dbPath + ".snapshot"
	if err := saveSnapshot(t.Context(), db, path); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unprotected snapshot")
	}
	if err := db.SetPort(t.Context(), 9080); err != nil {
		t.Fatal(err)
	}
	if err := saveSnapshot(t.Context(), db, path); !os.IsExist(err) {
		t.Fatal("overwrote previous snapshot")
	}
	copy := openStore(t, path)
	if got, err := copy.Port(t.Context()); err != nil || got != 9020 {
		t.Fatal("invalid settings")
	}
	if aliases, err := copy.DeviceAliases(t.Context()); err != nil || aliases[mac] != "书房电脑" {
		t.Fatalf("snapshot aliases: %v, %v", aliases, err)
	}
	checkSession(t, copy, id, account, true)
}
