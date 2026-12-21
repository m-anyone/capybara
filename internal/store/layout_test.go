package store

import (
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/layout"
)

func TestDatabaseDirectoryMigration(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, DefaultPath)
	if err := os.MkdirAll(filepath.Join(root, layout.Dir), 0755); err != nil {
		t.Fatal(err)
	}
	db := openStore(t, path)
	if err := db.SetPort(t.Context(), 9090); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := layout.PrepareData(root, true); err != nil {
		t.Fatal(err)
	}
	actual, err := databasePath(root, path)
	if err != nil || actual != filepath.Join(root, layout.Data, filepath.Base(path)) {
		t.Fatal(actual, err)
	}
	if after, err := os.Stat(actual); err != nil || !os.SameFile(before, after) {
		t.Fatal("migration replaced database", err)
	}
	// 旧连接与新连接继续共享同一数据库和日志.
	reopened := openStore(t, actual)
	if port, err := reopened.Port(t.Context()); err != nil || port != 9090 {
		t.Fatal(port, err)
	}
	if err := reopened.SetPort(t.Context(), 8081); err != nil {
		t.Fatal(err)
	}
	if port, err := db.Port(t.Context()); err != nil || port != 8081 {
		t.Fatal(port, err)
	}
	if err := db.SetPort(t.Context(), 8082); err != nil {
		t.Fatal(err)
	}
	if port, err := reopened.Port(t.Context()); err != nil || port != 8082 {
		t.Fatal(port, err)
	}
}
