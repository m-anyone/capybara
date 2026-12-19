package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Migration 将所有表结构变更保留在同一个写事务中. 在线更新时, 候选程序
// 可先检查监听和管理访问, 等程序文件切换并同步到磁盘后再提交数据库.
type Migration struct {
	db *sql.DB
	tx *sql.Tx
}

// Prepare 返回后由调用方 defer Close, 启动中断时 SQLite 会回滚未提交的迁移.
func Prepare(path string) (*Migration, error) {
	db, err := connect(path)
	if err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize SQLite: %w", err)
	}
	m := &Migration{db: db, tx: tx}
	if err := migrate(tx); err != nil {
		m.Close()
		return nil, fmt.Errorf("initialize SQLite: %w", err)
	}
	return m, nil
}

func migrate(tx *sql.Tx) error {
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	// 每项迁移从对应的 user_version 向前升级一级, 新建数据库也走同一路径.
	migrations := []string{
		schema, rebootSchema, powerSchema, deviceNotesSchema, migrateCronSchema,
		portSchema, trafficResetSchema, trafficArchiveSchema, configImportSchema,
	}
	if version < 0 || version > len(migrations) {
		return fmt.Errorf("unsupported schema version %d", version)
	}
	for _, migration := range migrations[version:] {
		if _, err := tx.Exec(migration); err != nil {
			return err
		}
	}
	_, err := settings(context.Background(), tx)
	return err
}

// Port 从当前迁移事务读取端口, 包括本次新建的列和默认值.
func (m *Migration) Port() (int, error) {
	return readPort(context.Background(), m.tx)
}

// Commit 成功后将连接的所有权转交给 Store.
func (m *Migration) Commit() (*Store, error) {
	if err := m.tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit SQLite migration: %w", err)
	}
	s := &Store{db: m.db, now: time.Now}
	m.db = nil
	return s, nil
}

func (m *Migration) Close() error {
	if m.db == nil {
		return nil
	}
	err := m.tx.Rollback()
	if errors.Is(err, sql.ErrTxDone) {
		err = nil
	}
	err = errors.Join(err, m.db.Close())
	m.db = nil
	return err
}
