package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

var ErrTrafficArchiveConflict = errors.New("traffic archive fingerprint changed")

// ArchiveTrafficDay 将一天内所有设备的增量与日期指纹一次提交. day 是路由器上的
// 文件日期, start 是 nlbwmon 本周期起点 (UTC 零点). 事务成功后调用方可清理对应文件.
func (s *Store) ArchiveTrafficDay(ctx context.Context, day, fingerprint string, start time.Time, rows map[string]TrafficCounts) error {
	if _, err := time.Parse(time.DateOnly, day); err != nil || fingerprint == "" || start.IsZero() || !start.Equal(start.Truncate(24*time.Hour)) {
		return errTrafficArchive
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var saved string
	err = tx.QueryRowContext(ctx, "SELECT fingerprint FROM traffic_archive_days WHERE day=?", day).Scan(&saved)
	if err == nil {
		if saved != fingerprint {
			return ErrTrafficArchiveConflict
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO traffic_archive_days(day,fingerprint) VALUES(?,?)", day, fingerprint); err != nil {
		return err
	}
	for mac, counts := range rows {
		if err := addTraffic(ctx, tx, mac, day, start.Unix(), counts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func addTraffic(ctx context.Context, tx *sql.Tx, mac, day string, start int64, counts TrafficCounts) error {
	// 在写锁内读取最新基准. 重置之前的周期跳过, 重置当日按方向分别扣除基准.
	reset, err := trafficReset(ctx, tx, mac)
	if err != nil {
		return err
	}
	// 以重置时的本地文件名为准, 防止后续调整时区将基准错扣到相邻日期.
	order := cmp.Compare(day, reset.Day)
	if reset.Day == "" {
		order = cmp.Compare(start/86400, reset.At/86400)
	}
	if reset.Pending || order < 0 {
		return nil
	}
	if order == 0 {
		counts.Upload -= min(reset.Upload, counts.Upload)
		counts.Download -= min(reset.Download, counts.Download)
	}
	if counts == (TrafficCounts{}) {
		return nil
	}

	_, prior, err := scanTrafficTotal(tx.QueryRowContext(ctx, selectTrafficTotals+" WHERE mac=?", mac))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if counts.Upload > math.MaxUint64-prior.Upload || counts.Download > math.MaxUint64-prior.Download {
		return errors.New("traffic archive counter overflow")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO traffic_totals(mac,upload,download) VALUES(?,?,?)
		ON CONFLICT(mac) DO UPDATE SET upload=excluded.upload, download=excluded.download`,
		mac, trafficBytes(prior.Upload+counts.Upload), trafficBytes(prior.Download+counts.Download))
	return err
}
