package main

import (
	"database/sql"
	"errors"
	"net"
	"path/filepath"
	"testing"

	"capybara/internal/store"
	"capybara/internal/update"
)

// 通过实际启动入口模拟端口占用. 候选程序的监听检查失败时,
// 主库应保持旧版本可读, 并立即释放 SQLite 写事务.
func TestStartupKeepsSchemaOnListenerFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "capybara.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec("DROP TABLE config_import_step; DROP TABLE config_import; DROP TABLE traffic_archive_days; DROP TABLE traffic_totals; DROP TABLE traffic_resets; PRAGMA user_version=6"); err != nil {
		t.Fatal(err)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	s := startup{addr: busy.Addr().String(), path: path}
	restart, err := s.run(t.Context(), nil, update.NewProgram(path), "")
	var operation *net.OpError
	if restart || !errors.As(err, &operation) || operation.Op != "listen" {
		t.Fatalf("expected listener failure, got %v, %v", restart, err)
	}
	var version int
	if err := raw.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 6 {
		t.Fatalf("old program needs schema 6, got %d: %v", version, err)
	}
	if _, err := raw.Exec("UPDATE settings SET port=9090"); err != nil {
		t.Fatal(err)
	}
}
