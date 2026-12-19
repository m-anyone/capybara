package update

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const trialKey = "CAPYBARA_UPDATE_TRIAL"
const rolledBack = "CAPYBARA_UPDATE_ROLLBACK"

type Trial struct {
	executable string
	target     string
	database   string
	snapshot   string
}

func trial(staged, target, database string) *Trial {
	return &Trial{executable: staged, target: target, database: database, snapshot: database + filepath.Base(staged)}
}

// 先启动候选文件, 原程序仍留在 procd 使用的固定位置. exec 保留 PID, 启动参数和日志管道.
func (p *Program) Exec(ctx context.Context, database string, snapshot func(context.Context, string) error) error {
	if !p.Supported() || p.staged == "" {
		return errInstall
	}
	return trial(p.staged, p.path, database).launch(ctx, snapshot)
}

func (t *Trial) launch(ctx context.Context, snapshot func(context.Context, string) error) error {
	if err := snapshot(ctx, t.snapshot); err != nil {
		return ErrStorage
	}
	defer os.Remove(t.snapshot)
	return syscall.Exec(t.executable, os.Args, append(os.Environ(), trialKey+"=1"))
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
		!strings.HasPrefix(filepath.Base(exe), stagingPrefix) || !running(exe) {
		return nil, errInstall
	}
	return trial(exe, target, database), nil
}

func WasRolledBack() bool {
	failed := os.Getenv(rolledBack) == "1"
	os.Unsetenv(rolledBack)
	return failed
}

// 新程序完成数据库迁移, 监听和管理访问检查后, 才替换启动文件.
func (t *Trial) Commit() error {
	if t == nil {
		return nil
	}
	if err := os.Rename(t.executable, t.target); err != nil {
		return err
	}
	t.executable = ""
	_ = os.Remove(t.snapshot)
	return nil
}

func (t *Trial) restore() error {
	if err := os.Rename(t.snapshot, t.database); err != nil {
		return err
	}
	_ = os.Remove(t.executable)
	return nil
}

// 上层已关闭本次启动使用的数据库. 仅在新服务尚未就绪时回退.
func (t *Trial) Rollback() error {
	if t == nil || t.executable == "" {
		return nil
	}
	if err := t.restore(); err != nil {
		return err
	}
	return syscall.Exec(t.target, os.Args, append(os.Environ(), rolledBack+"=1"))
}
