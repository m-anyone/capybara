// Package store 管理卡皮巴拉自己的设置和会话.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

const DefaultPath = "/etc/capybara/capybara.db"

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func Open(path string) (*Store, error) {
	m, err := Prepare(path)
	if err != nil {
		return nil, err
	}
	defer m.Close()
	return m.Commit()
}

func connect(path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := prepareFile(path); err != nil {
		return nil, err
	}
	// 单连接串行写入. 命令行和服务进程共享文件时, 写事务在读配置前取得锁.
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(3000)&_pragma=synchronous(FULL)&_txlock=immediate"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (s *Store) Close() error { return s.db.Close() }

func prepareFile(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	// 目录同时保护 SQLite 的临时日志. 避免对用户提供的共享目录改权限.
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("database requires an owner-only directory (0700): %s", dir)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	sys := stat.Sys().(*syscall.Stat_t)
	if !stat.Mode().IsRegular() || sys.Nlink != 1 || sys.Uid != uint32(os.Geteuid()) {
		return errors.New("unsafe database file")
	}
	if stat.Mode().Perm() != 0600 {
		return f.Chmod(0600)
	}
	return nil
}

const schema = `
CREATE TABLE settings (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  session_ttl_seconds INTEGER NOT NULL CHECK (session_ttl_seconds BETWEEN 60 AND 259200),
  max_sessions INTEGER NOT NULL CHECK (max_sessions BETWEEN 1 AND 1024),
  port INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535)
) STRICT;
INSERT INTO settings VALUES(1,259200,64,8080);
CREATE TABLE sessions (
  id_hash BLOB PRIMARY KEY CHECK(length(id_hash) = 32),
  account_tag BLOB NOT NULL CHECK(length(account_tag) = 32),
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL CHECK (expires_at > created_at)
) STRICT, WITHOUT ROWID;
` + powerSchema + deviceNotesSchema + trafficResetSchema + trafficArchiveSchema + configImportSchema
