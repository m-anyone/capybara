package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

const maxConfigSnapshot = 12 << 20

const configImportSchema = `
CREATE TABLE config_import (
  id INTEGER PRIMARY KEY CHECK(id = 1),
  digest BLOB NOT NULL CHECK(length(digest) = 32),
  before_json BLOB NOT NULL CHECK(length(before_json) BETWEEN 1 AND 12582912),
  target_json BLOB NOT NULL CHECK(length(target_json) BETWEEN 1 AND 12582912)
) STRICT;
CREATE TABLE config_import_step (
  id INTEGER PRIMARY KEY CHECK(id = 1),
  pending INTEGER NOT NULL CHECK(pending BETWEEN 0 AND 15),
  pending_digest BLOB NOT NULL CHECK(length(pending_digest) = 32)
) STRICT;
`

// ConfigImport 只在跨系统导入期间保存. Pending 的第 0 到 3 位分别标记待撤回的
// 自定义 host, 设备名, 时区和重启计划. 每一步恢复成功后单独清除对应位.
type ConfigImport struct {
	Before, Target []byte
	Pending        int
}

func validConfigSnapshot(data []byte) bool {
	return len(data) <= maxConfigSnapshot && utf8.Valid(data) && json.Valid(data)
}

// 用 JSON 中禁止的原始 NUL 分隔两份快照, 检测意外损坏后仍符合 JSON 语法的数据.
func snapshotDigest(before, target []byte) []byte {
	h := sha256.New()
	h.Write(before)
	h.Write([]byte{0})
	h.Write(target)
	return h.Sum(nil)
}

// 进度损坏后可能仍在有效范围内. 将待撤回的步骤与对应快照的摘要一起校验.
func importPendingDigest(digest []byte, pending int) []byte {
	h := sha256.New()
	h.Write(digest)
	h.Write([]byte{byte(pending)})
	return h.Sum(nil)
}

func (s *Store) BeginConfigImport(ctx context.Context, before, target []byte) error {
	if !validConfigSnapshot(before) || !validConfigSnapshot(target) {
		return errors.New("invalid configuration import snapshots")
	}
	// 固定主键仲裁并发导入. 进度单独存放, 更新时只写一个小表.
	digest := snapshotDigest(before, target)
	return s.updateConfigImport(ctx, func(tx *sql.Tx) error {
		if err := checkImportWrite(tx.ExecContext(ctx, `INSERT INTO config_import_step
			(id,pending,pending_digest) VALUES(1,0,?)`, importPendingDigest(digest, 0))); err != nil {
			return err
		}
		return checkImportWrite(tx.ExecContext(ctx, `INSERT INTO config_import
			(id,digest,before_json,target_json) VALUES(1,?,?,?)`, digest, before, target))
	})
}

// 全连接让快照或步骤缺失时仍返回一行, 触发校验错误. 在读取前限制 BLOB 大小.
const importStepSelect = `SELECT pending, CASE WHEN length(digest)=32 THEN digest END,
	CASE WHEN length(pending_digest)=32 THEN pending_digest END`
const importStepFrom = ` FROM config_import FULL JOIN config_import_step USING(id)`

var ErrConfigImportCorrupt = errors.New("corrupt configuration import record")

func validImportSteps(pending int, digest, pendingDigest []byte) bool {
	return pending >= 0 && pending <= 0b1111 && len(digest) == sha256.Size &&
		bytes.Equal(pendingDigest, importPendingDigest(digest, pending))
}

// PendingConfigImportSteps 供手动保存时只查恢复位和摘要. 命中待恢复项后再读取并核验完整快照.
func (s *Store) PendingConfigImportSteps(ctx context.Context) (int, error) {
	pending, _, err := s.ConfigImportStatus(ctx)
	return pending, err
}

// ConfigImportStatus 区分已结束的导入和仍需清理的零进度记录, 仅读取进度与摘要.
func (s *Store) ConfigImportStatus(ctx context.Context) (steps int, exists bool, err error) {
	var pending int
	var digest, pendingDigest []byte
	err = s.db.QueryRowContext(ctx, importStepSelect+importStepFrom).Scan(&pending, &digest, &pendingDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if !validImportSteps(pending, digest, pendingDigest) {
		return 0, false, ErrConfigImportCorrupt
	}
	return pending, true, nil
}

func (s *Store) PendingConfigImport(ctx context.Context) (*ConfigImport, error) {
	var row ConfigImport
	var digest, pendingDigest []byte
	err := s.db.QueryRowContext(ctx, importStepSelect+`,
		CASE WHEN length(before_json) <= ? THEN before_json END,
		CASE WHEN length(target_json) <= ? THEN target_json END`+importStepFrom, maxConfigSnapshot, maxConfigSnapshot).
		Scan(&row.Pending, &digest, &pendingDigest, &row.Before, &row.Target)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !validImportSteps(row.Pending, digest, pendingDigest) || !validConfigSnapshot(row.Before) ||
		!validConfigSnapshot(row.Target) || !bytes.Equal(digest, snapshotDigest(row.Before, row.Target)) {
		return nil, ErrConfigImportCorrupt
	}
	return &row, nil
}

func (s *Store) SetConfigImportPending(ctx context.Context, pending int) error {
	return s.updateConfigImport(ctx, func(tx *sql.Tx) error {
		var digest []byte
		if err := tx.QueryRowContext(ctx, "SELECT digest FROM config_import WHERE id=1 AND length(digest)=32").Scan(&digest); err != nil {
			return err
		}
		return checkImportWrite(tx.ExecContext(ctx, `UPDATE config_import_step SET pending=?,pending_digest=?
			WHERE id=1`, pending, importPendingDigest(digest, pending)))
	})
}

// FinishConfigImport 将应用配置与恢复记录一起提交. 回滚成功后传 nil 仅清除记录.
func (s *Store) FinishConfigImport(ctx context.Context, cfg *Config) error {
	if cfg != nil && !cfg.Valid() {
		return errors.New("invalid application config")
	}
	return s.updateConfigImport(ctx, func(tx *sql.Tx) error {
		if err := checkImportWrite(tx.ExecContext(ctx, "DELETE FROM config_import_step WHERE id=1")); err != nil {
			return err
		}
		if err := checkImportWrite(tx.ExecContext(ctx, "DELETE FROM config_import WHERE id=1")); err != nil {
			return err
		}
		if cfg == nil {
			return nil
		}
		return writeConfig(ctx, tx, *cfg)
	})
}

// 仅在导入事务期间启用 EXTRA. 删除回滚日志后同步目录, 再交由调用方写入系统配置.
func (s *Store) updateConfigImport(ctx context.Context, update func(*sql.Tx) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA synchronous=EXTRA"); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA synchronous=FULL")
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := update(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func checkImportWrite(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("expected one configuration import record")
	}
	return nil
}
