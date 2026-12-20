package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

var ErrTrafficArchiveConflict = errors.New("traffic archive fingerprint changed")

// ArchiveTrafficDay 按路由器上的文件日期一次提交所有设备的增量与指纹. 事务成功后调用方可清理对应文件.
func (s *Store) ArchiveTrafficDay(ctx context.Context, day, fingerprint string, rows map[string]TrafficCounts) error {
	if _, err := time.Parse(time.DateOnly, day); err != nil || fingerprint == "" {
		return errTrafficArchive
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	saved, err := archiveFingerprint(ctx, tx, day)
	if err != nil {
		return err
	}
	if saved != "" {
		if saved != fingerprint {
			return ErrTrafficArchiveConflict
		}
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO traffic_archive_days(day,fingerprint) VALUES(?,?)", day, fingerprint); err != nil {
		return err
	}
	for mac, counts := range rows {
		if err := addTraffic(ctx, tx, mac, day, counts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func addTraffic(ctx context.Context, tx *sql.Tx, mac, day string, counts TrafficCounts) error {
	// 在写锁内读取最新基准. 重置之前的周期跳过, 重置当日按方向分别扣除基准.
	reset, err := trafficReset(ctx, tx, mac)
	if err != nil {
		return err
	}
	// 以重置时的本地文件名为准, 防止后续调整时区将基准错扣到相邻日期.
	if reset.Pending || day < reset.Day {
		return nil
	}
	if day == reset.Day {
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
