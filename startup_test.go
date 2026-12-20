package main

import (
	"database/sql"
	"errors"
	"net"
	"path/filepath"
	"testing"

	"capybara/internal/update"
)

// 通过实际启动入口模拟端口占用. 候选程序的监听检查失败时,
// 空库应撤销未提交的初始表结构并立即释放写事务.
func TestStartupKeepsSchemaOnListenerFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "capybara.db")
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
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var version int
	if err := raw.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 0 {
		t.Fatalf("database initialized on listener failure: %d, %v", version, err)
	}
	if _, err := raw.Exec("CREATE TABLE settings(id INTEGER)"); err != nil {
		t.Fatal(err)
	}
}
