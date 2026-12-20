package store

import (
	"context"
	"database/sql"
	"strings"
)

const deviceNotesSchema = `
CREATE TABLE device_notes (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  note TEXT NOT NULL CHECK (length(note) BETWEEN 1 AND 64)
) STRICT, WITHOUT ROWID;
`

type DeviceNote struct {
	MAC  string `json:"mac"`
	Note string `json:"note"`
}

// DeviceNoteConflict 保留冲突时的备注, 供原设备已离线的页面核对.
type DeviceNoteConflict struct {
	Current string
}

func (*DeviceNoteConflict) Error() string { return "device note changed" }

func (s *Store) SetDeviceNote(ctx context.Context, mac, expected, note string) error {
	// SQLite 写事务在读取前取得锁. 只比较当前 MAC, 记录缺失和清空统一用空字符串表示.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current string
	err = tx.QueryRowContext(ctx, "SELECT note FROM device_notes WHERE mac=?", mac).Scan(&current)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if current == note {
		return nil
	}
	if current != expected {
		return &DeviceNoteConflict{Current: current}
	}
	if note == "" {
		_, err = tx.ExecContext(ctx, "DELETE FROM device_notes WHERE mac=?", mac)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO device_notes(mac,note) VALUES(?,?)
			ON CONFLICT(mac) DO UPDATE SET note=excluded.note`, mac, note)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// 一次查询当前列表中的设备, 避免长期离线设备的备注占用内存.
func (s *Store) DeviceNotes(ctx context.Context, macs []string) (map[string]string, error) {
	notes := make(map[string]string)
	if len(macs) == 0 {
		return notes, nil
	}
	args := make([]any, len(macs))
	for i, mac := range macs {
		args[i] = mac
	}
	params := strings.Repeat("?,", len(macs)-1) + "?"
	rows, err := s.db.QueryContext(ctx, "SELECT mac,note FROM device_notes WHERE mac IN ("+params+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var mac, note string
		if err := rows.Scan(&mac, &note); err != nil {
			return nil, err
		}
		notes[mac] = note
	}
	return notes, rows.Err()
}
