package store

import (
	"context"
	"database/sql"
)

// HasDeviceRecord 按 MAC 查询本地已知的设备, 包括仅保留别名的离线设备.
func (s *Store) HasDeviceRecord(ctx context.Context, mac string) (bool, error) {
	if !validDeviceMAC(mac) {
		return false, errDeviceHistory
	}
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM device_history WHERE mac=?1)
		OR EXISTS(SELECT 1 FROM device_aliases WHERE mac=?1)`, mac).Scan(&found)
	return found, err
}

// DeleteDeviceRecord 仅清理本地记录时, 在写事务内同时核对历史, 别名和清理任务.
func (s *Store) DeleteDeviceRecord(ctx context.Context, mac string, lastSeen int64, alias string) (bool, error) {
	if !validDeviceMAC(mac) || lastSeen < 0 {
		return false, errDeviceHistory
	}
	if !ValidDeviceAlias(alias) {
		return false, ErrInvalidDeviceAlias
	}
	if lastSeen == 0 && alias == "" {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var match bool
	err = tx.QueryRowContext(ctx, `SELECT `+sameDeviceHistory+`
		AND coalesce((SELECT alias FROM device_aliases WHERE mac=?1),'')=?3
		AND NOT EXISTS(SELECT 1 FROM device_cleanups WHERE mac=?1)`, mac, lastSeen, alias).Scan(&match)
	if err != nil || !match {
		return false, err
	}
	return commitDeviceDeletion(ctx, tx, mac, lastSeen)
}

// 调用方已在写事务内核对原值. 直接删除和完成系统清理时使用相同的提交步骤.
func commitDeviceDeletion(ctx context.Context, tx *sql.Tx, mac string, lastSeen int64) (bool, error) {
	if lastSeen > 0 {
		ok, err := deviceChanged(tx.ExecContext(ctx, "DELETE FROM device_history WHERE mac=? AND last_seen=?", mac, lastSeen))
		if err != nil || !ok {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM device_aliases WHERE mac=?", mac); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
