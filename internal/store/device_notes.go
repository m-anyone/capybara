package store

import (
	"context"
	"strings"
)

const deviceNotesSchema = `
CREATE TABLE device_notes (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  note TEXT NOT NULL CHECK (length(note) BETWEEN 1 AND 64)
) STRICT, WITHOUT ROWID;
PRAGMA user_version = 4;
`

// 仅以规范化的 MAC 关联用户备注. 清空时同时删除关联记录.
func (s *Store) SetDeviceNote(ctx context.Context, mac, note string) error {
	if note == "" {
		_, err := s.db.ExecContext(ctx, "DELETE FROM device_notes WHERE mac=?", mac)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO device_notes(mac,note) VALUES(?,?)
		ON CONFLICT(mac) DO UPDATE SET note=excluded.note WHERE note<>excluded.note`, mac, note)
	return err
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
