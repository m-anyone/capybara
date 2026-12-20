package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"time"
)

// 每台设备只保留一对累计值. 每个已提交日期保留一条文件指纹, 支持断电重试和日期空洞.
const trafficArchiveSchema = `
ALTER TABLE traffic_resets ADD COLUMN reset_day TEXT NOT NULL DEFAULT '' CHECK (length(reset_day) IN (0, 10));
CREATE TABLE traffic_totals (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  upload BLOB NOT NULL CHECK (length(upload) = 8),
  download BLOB NOT NULL CHECK (length(download) = 8)
) STRICT, WITHOUT ROWID;
CREATE TABLE traffic_archive_days (
  day TEXT PRIMARY KEY CHECK (length(day) = 10),
  fingerprint TEXT NOT NULL CHECK (length(fingerprint) > 0)
) STRICT, WITHOUT ROWID;
PRAGMA user_version = 8;
`

type TrafficCounts struct {
	Upload   uint64
	Download uint64
}

type TrafficArchive struct {
	Totals map[string]TrafficCounts
	Days   map[string]string
}

var errTrafficArchive = errors.New("invalid traffic archive")

const selectTrafficTotals = "SELECT mac,upload,download FROM traffic_totals"

func scanTrafficTotal(row interface{ Scan(...any) error }) (string, TrafficCounts, error) {
	var mac string
	var up, down []byte
	if err := row.Scan(&mac, &up, &down); err != nil {
		return "", TrafficCounts{}, err
	}
	if !validTrafficMAC(mac) || len(up) != 8 || len(down) != 8 {
		return "", TrafficCounts{}, errTrafficArchive
	}
	return mac, TrafficCounts{binary.BigEndian.Uint64(up), binary.BigEndian.Uint64(down)}, nil
}

// cron 按待清理文件的日期查主键. 空串表示尚未提交, 归档时在写事务内再次核对.
func (s *Store) TrafficArchiveFingerprint(ctx context.Context, day string) (string, error) {
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return "", errTrafficArchive
	}
	return archiveFingerprint(ctx, s.db, day)
}

func archiveFingerprint(ctx context.Context, q queryer, day string) (string, error) {
	var saved string
	err := q.QueryRowContext(ctx, "SELECT fingerprint FROM traffic_archive_days WHERE day=?", day).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if saved == "" {
		return "", errTrafficArchive
	}
	return saved, nil
}

// 已归档日期只追加. 历史统计结束时只需核对扫描期间新增的提交.
func (s *Store) TrafficArchiveCount(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM traffic_archive_days").Scan(&count)
	return count, err
}

// TrafficArchive 在同一快照中读取日期和累计, 供统计任务排除已计入 SQLite 的原始文件.
func (s *Store) TrafficArchive(ctx context.Context) (TrafficArchive, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return TrafficArchive{}, err
	}
	defer tx.Rollback()
	days, err := tx.QueryContext(ctx, "SELECT day,fingerprint FROM traffic_archive_days")
	if err != nil {
		return TrafficArchive{}, err
	}
	defer days.Close()
	a := TrafficArchive{Totals: make(map[string]TrafficCounts), Days: make(map[string]string)}
	for days.Next() {
		var day, fingerprint string
		if err := days.Scan(&day, &fingerprint); err != nil {
			return TrafficArchive{}, err
		}
		if _, err := time.Parse(time.DateOnly, day); err != nil || fingerprint == "" {
			return TrafficArchive{}, errTrafficArchive
		}
		a.Days[day] = fingerprint
	}
	if err := days.Err(); err != nil {
		return TrafficArchive{}, err
	}
	totals, err := tx.QueryContext(ctx, selectTrafficTotals)
	if err != nil {
		return TrafficArchive{}, err
	}
	defer totals.Close()
	for totals.Next() {
		mac, total, err := scanTrafficTotal(totals)
		if err != nil {
			return TrafficArchive{}, err
		}
		a.Totals[mac] = total
	}
	if err := totals.Err(); err != nil {
		return TrafficArchive{}, err
	}
	if err := tx.Commit(); err != nil {
		return TrafficArchive{}, err
	}
	return a, nil
}
