package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"capybara/internal/rebootlock"
)

const trialKey = "CAPYBARA_UPDATE_TRIAL"
const rolledBack = "CAPYBARA_UPDATE_ROLLBACK"

type Trial struct {
	executable string
	target     string
	snapshot   string
	cleanupPair
}

func trial(staged, target, database string) *Trial {
	return &Trial{executable: staged, target: target, snapshot: database + filepath.Base(staged)}
}

// 先启动候选文件, 原程序仍留在 procd 使用的固定位置. exec 保留 PID, 启动参数和日志管道.
func (p *Program) Exec(ctx context.Context, snapshot func(context.Context, string) error) error {
	if !p.Supported() || p.staged == "" {
		return errInstall
	}
	return trial(p.staged, p.path, p.database).launch(ctx, snapshot)
}

func (t *Trial) launch(ctx context.Context, snapshot func(context.Context, string) error) error {
	if err := snapshot(ctx, t.snapshot); err != nil {
		return ErrStorage
	}
	defer os.Remove(t.snapshot)
	return syscall.Exec(t.executable, os.Args, append(os.Environ(), trialKey+"=1"))
}

// 在线更新只支持固定安装路径. 通过独立文件锁保护下载、试运行和启动清理,
// 配置命令与关机记录通过 SQLite 写事务协调, 只需确认安装目录已落盘.
func LockService() (*os.File, error) {
	if os.Getenv(trialKey) != "1" && !running(installed) {
		return nil, nil
	}
	return rebootlock.Exclusive("/var/run/capybara-update.lock")
}

func SyncInstalled() error {
	if running(installed) {
		return syncParent(installed)
	}
	return nil
}

func BeginTrial(database string) (*Trial, error) {
	return beginTrial(database, installed)
}

func beginTrial(database, target string) (*Trial, error) {
	if os.Getenv(trialKey) != "1" {
		return nil, nil
	}
	os.Unsetenv(trialKey)
	exe, err := os.Executable()
	if err != nil || filepath.Dir(exe) != filepath.Dir(target) ||
		!candidateName(filepath.Base(exe)) || !running(exe) {
		return nil, errInstall
	}
	t := trial(exe, target, database)
	if err := t.mark(); err != nil {
		return nil, err
	}
	return t, nil
}

func WasRolledBack() bool {
	failed := os.Getenv(rolledBack) == "1"
	os.Unsetenv(rolledBack)
	return failed
}

// 候选程序在打开 SQLite 前将快照本身标记为待完成. 兼容只生成普通快照的旧版.
// 先持久化候选文件所在目录, 使掉电后可以通过同名候选文件判断切换进度.
func (t *Trial) mark() error {
	if err := syncParent(t.executable); err != nil {
		return err
	}
	pending := t.snapshot + pendingSuffix
	marker := trackFile(t.snapshot, 0600)
	if marker.info == nil || !absent(pending) {
		return errInstall
	}
	if err := os.Rename(t.snapshot, pending); err != nil {
		return err
	}
	t.snapshot = pending
	marker.path = pending
	t.cleanupPair = cleanupPair{marker: marker, candidate: trackFile(t.executable, 0755)}
	return syncParent(t.snapshot)
}

// 程序切换是升级的分界点. rename 成功后即使同步失败也应由固定路径上的
// 程序重新启动, 数据库此时仍可回滚. 同步成功后才允许提交 SQLite 迁移.
func (t *Trial) Activate() error {
	if t == nil {
		return nil
	}
	if err := os.Rename(t.executable, t.target); err != nil {
		return err
	}
	t.executable = ""
	t.candidate = cleanupFile{}
	return syncParent(t.target)
}

// 调用方已回滚未提交的 SQLite 事务. 保留原库中包括命令行更改在内的全部已提交数据.
func (t *Trial) Rollback() error {
	if t == nil || t.executable == "" {
		return nil
	}
	// 清理失败时仍启动原版, 留给下次启动重试.
	_ = t.cleanup()
	return syscall.Exec(t.target, os.Args, append(os.Environ(), rolledBack+"=1"))
}

func syncParent(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
