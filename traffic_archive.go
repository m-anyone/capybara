package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/rebootlock"
	"capybara/internal/store"
	"capybara/internal/traffic"
)

const archiveCommand = "archive-traffic"

// 独立进程与 Web 服务共用数据库. cron 重入和手动重试只允许一个归档进程操作文件.
func runTrafficArchive(path string) error {
	lock, err := rebootlock.Exclusive("/var/run/capybara-traffic.lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	device := openwrt.New()
	if err := openwrt.CheckTrafficTarget(path); err != nil {
		return err
	}
	// 避免挂载点丢失时在空目录中新建另一份库并清理原始统计.
	original, err := os.Lstat(path)
	if err != nil || !original.Mode().IsRegular() || original.Size() == 0 {
		return traffic.ErrArchiveWrite
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return traffic.ErrArchiveWrite
	}
	defer dir.Close()
	db, err := store.Open(path)
	if err != nil {
		return traffic.ErrArchiveWrite
	}
	defer db.Close()
	syncDB := func() error {
		current, err := os.Lstat(path)
		if err != nil || !os.SameFile(current, original) || openwrt.CheckTrafficTarget(path) != nil {
			return traffic.ErrArchiveWrite
		}
		return dir.Sync()
	}
	count, err := traffic.Compact(ctx, device, db, syncDB)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		diagnostics.Info(ctx, "traffic.compact", "success", slog.Int("count", count))
	}
	return err
}

func archiveFailure(err error) {
	reason := "unavailable"
	switch {
	case errors.Is(err, rebootlock.ErrBusy):
		reason = "busy"
	case errors.Is(err, openwrt.ErrNLBWMissing):
		reason = "not_installed"
	case errors.Is(err, openwrt.ErrNLBWStopped):
		reason = "stopped"
	case errors.Is(err, traffic.ErrNotDaily):
		reason = "daily"
	case errors.Is(err, openwrt.ErrTrafficConfig):
		reason = "config_changed"
	case errors.Is(err, traffic.ErrArchiveRead):
		reason = "archive_day"
	case errors.Is(err, traffic.ErrArchiveWrite):
		reason = "database"
	case errors.Is(err, traffic.ErrArchiveCleanup):
		reason = "archive_cleanup"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	}
	diagnostics.Error(context.Background(), "traffic.compact", "failed", diagnostics.Reason(reason))
}
