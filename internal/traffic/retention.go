package traffic

import (
	"context"
	"errors"
	"slices"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const retainedDays = 30

var (
	ErrArchiveRead    = errors.New("traffic: archive unavailable or changed")
	ErrArchiveWrite   = errors.New("traffic: could not commit archive")
	ErrArchiveCleanup = errors.New("traffic: could not remove archived file")
)

type archiveSource interface {
	Source
	TrafficFingerprint(context.Context, string) (string, error)
	VerifyTrafficDay(context.Context, string, string, map[string]openwrt.Traffic) error
	RemoveTrafficDay(context.Context, string, string) error
}

type archiveStore interface {
	TrafficArchiveFingerprint(context.Context, string) (string, error)
	ArchiveTrafficDay(context.Context, string, string, time.Time, map[string]store.TrafficCounts) error
}

// Compact 每天由独立进程执行. 当前周期和之前 29 个周期仍由 nlbwmon 负责.
// 先处理最旧文件. 单日损坏时继续处理其他日期, 数据库故障则保留剩余原件.
func Compact(ctx context.Context, src archiveSource, db archiveStore, syncDB func() error) (int, error) {
	daily, err := src.TrafficDaily(ctx)
	if err != nil {
		return 0, err
	}
	if !daily {
		return 0, ErrNotDaily
	}
	now, err := src.LocalTime(ctx)
	if err != nil {
		return 0, err
	}
	files, err := src.TrafficFiles(ctx)
	// Web 服务停运时 cron 仍能报告低空间, 并继续尝试安全归档以回收空间.
	if files.Available != nil && *files.Available < storageReserve {
		warnLowSpace(ctx, *files.Available)
	}
	if err != nil {
		return 0, ErrArchiveRead
	}
	start := cycleStart(now)
	queue := orderedDays(start, files.Days)
	if len(queue) == 0 || queue[len(queue)-1].age < retainedDays {
		return 0, nil
	}
	var first error
	var count int
	for _, day := range slices.Backward(queue) {
		if day.age < retainedDays {
			break
		}
		if err := ctx.Err(); err != nil {
			return count, err
		}
		saved, err := db.TrafficArchiveFingerprint(ctx, day.name)
		if err != nil {
			return count, ErrArchiveWrite
		}
		at := start.UTC().AddDate(0, 0, -day.age)
		err = compactDay(ctx, src, db, syncDB, day.name, at, saved)
		if err == nil {
			count++
		} else if errors.Is(err, ErrArchiveWrite) {
			return count, err
		} else if first == nil {
			first = err
		}
	}
	return count, first
}

func compactDay(ctx context.Context, src archiveSource, db archiveStore, syncDB func() error, day string, at time.Time, saved string) error {
	fingerprint, err := src.TrafficFingerprint(ctx, day)
	if err != nil || fingerprint == "" || (saved != "" && fingerprint != saved) {
		return ErrArchiveRead
	}
	// 断电后同一份已提交的文件只需补做清理. 新文件在 nlbw 解析前后必须完全一致.
	if saved == "" {
		rows, err := src.TrafficDay(ctx, day)
		if err != nil || rows == nil {
			return ErrArchiveRead
		}
		if err := src.VerifyTrafficDay(ctx, day, fingerprint, rows); err != nil {
			return ErrArchiveRead
		}
		counts := make(map[string]store.TrafficCounts, len(rows))
		for mac, row := range rows {
			counts[mac] = store.TrafficCounts(row)
		}
		if err := db.ArchiveTrafficDay(ctx, day, fingerprint, at, counts); err != nil {
			return ErrArchiveWrite
		}
	}
	// 先完成 SQLite 提交以及日志所在目录的同步, 再由文件层核验同一个指纹并清理.
	if err := syncDB(); err != nil {
		return ErrArchiveWrite
	}
	if ctx.Err() != nil || src.RemoveTrafficDay(ctx, day, fingerprint) != nil {
		return ErrArchiveCleanup
	}
	return nil
}
