package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"net"
)

// 重置基准属于本机的 nlbwmon 计数, 与可跨设备迁移的配置分别存储.
const trafficResetSchema = `
CREATE TABLE traffic_resets (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  reset_at INTEGER NOT NULL CHECK (reset_at > 0),
  upload BLOB NOT NULL CHECK (length(upload) = 8),
  download BLOB NOT NULL CHECK (length(download) = 8),
  pending INTEGER NOT NULL CHECK (pending IN (0, 1))
) STRICT, WITHOUT ROWID;
PRAGMA user_version = 7;
`

type TrafficReset struct {
	At       int64 // 路由器确认重置时的 Unix 秒数. 零值表示使用完整统计周期.
	Upload   uint64
	Download uint64
	Pending  bool // 实时计数恢复时再建立基准.
}

var errTrafficReset = errors.New("invalid device traffic reset")

func validResetMAC(mac string) bool {
	addr, err := net.ParseMAC(mac)
	return err == nil && len(addr) == 6 && addr[0]&1 == 0 && mac != "00:00:00:00:00:00" && addr.String() == mac
}

// SQLite INTEGER 是有符号整数. 以定长大端字节保存计数器, 完整保留 uint64 精度.
func trafficBytes(n uint64) []byte { return binary.BigEndian.AppendUint64(nil, n) }

func (s *Store) SetTrafficReset(ctx context.Context, mac string, reset TrafficReset) error {
	if !validResetMAC(mac) || reset.At <= 0 {
		return errTrafficReset
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO traffic_resets(mac,reset_at,upload,download,pending) VALUES(?,?,?,?,?)
		ON CONFLICT(mac) DO UPDATE SET reset_at=excluded.reset_at, upload=excluded.upload,
		download=excluded.download, pending=excluded.pending`,
		mac, reset.At, trafficBytes(reset.Upload), trafficBytes(reset.Download), reset.Pending)
	return err
}

// 恢复采样时原子比对全部旧值, 保护用户在查询期间发起的新重置.
func (s *Store) CompareAndSwapTrafficReset(ctx context.Context, mac string, before, after TrafficReset) (bool, error) {
	if !validResetMAC(mac) || before.At <= 0 || after.At <= 0 {
		return false, errTrafficReset
	}
	result, err := s.db.ExecContext(ctx, `UPDATE traffic_resets SET reset_at=?, upload=?, download=?, pending=?
		WHERE mac=? AND reset_at=? AND upload=? AND download=? AND pending=?`,
		after.At, trafficBytes(after.Upload), trafficBytes(after.Download), after.Pending,
		mac, before.At, trafficBytes(before.Upload), trafficBytes(before.Download), before.Pending)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

const selectTrafficResets = "SELECT mac,reset_at,upload,download,pending FROM traffic_resets"

func scanTrafficReset(row interface{ Scan(...any) error }) (string, TrafficReset, error) {
	var mac string
	var reset TrafficReset
	var upload, download []byte
	if err := row.Scan(&mac, &reset.At, &upload, &download, &reset.Pending); err != nil {
		return "", TrafficReset{}, err
	}
	if !validResetMAC(mac) || reset.At <= 0 || len(upload) != 8 || len(download) != 8 {
		return "", TrafficReset{}, errTrafficReset
	}
	reset.Upload = binary.BigEndian.Uint64(upload)
	reset.Download = binary.BigEndian.Uint64(download)
	return mac, reset, nil
}

func (s *Store) TrafficReset(ctx context.Context, mac string) (TrafficReset, error) {
	if !validResetMAC(mac) {
		return TrafficReset{}, errTrafficReset
	}
	_, reset, err := scanTrafficReset(s.db.QueryRowContext(ctx, selectTrafficResets+" WHERE mac=?", mac))
	if errors.Is(err, sql.ErrNoRows) {
		return TrafficReset{}, nil
	}
	return reset, err
}

// 一次读取全部基准, 供后台汇总历史时按设备筛选有效日期.
func (s *Store) TrafficResets(ctx context.Context) (map[string]TrafficReset, error) {
	rows, err := s.db.QueryContext(ctx, selectTrafficResets)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	resets := make(map[string]TrafficReset)
	for rows.Next() {
		mac, reset, err := scanTrafficReset(rows)
		if err != nil {
			return nil, err
		}
		resets[mac] = reset
	}
	return resets, rows.Err()
}
