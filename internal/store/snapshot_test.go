package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradeSnapshot(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "private", "service.db")
	db := openStore(t, dbPath)
	if err := db.SetPort(t.Context(), 9020); err != nil {
		t.Fatal(err)
	}
	var account [32]byte
	id, _, err := db.Create(t.Context(), "", account)
	if err != nil {
		t.Fatal(err)
	}
	path := dbPath + ".snapshot"
	if err := db.Snapshot(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unprotected snapshot")
	}
	if err := db.SetPort(t.Context(), 9080); err != nil {
		t.Fatal(err)
	}
	if err := db.Snapshot(t.Context(), path); !os.IsExist(err) {
		t.Fatal("overwrote previous snapshot")
	}
	copy := openStore(t, path)
	if got, err := copy.Port(t.Context()); err != nil || got != 9020 {
		t.Fatal("invalid settings")
	}
	checkSession(t, copy, id, account, true)
}
