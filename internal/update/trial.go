package update

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"capybara/internal/atomicfile"
	"capybara/internal/layout"
	"capybara/internal/rebootlock"
)

const trialKey = "CAPYBARA_UPDATE_TRIAL"
const rolledBack = "CAPYBARA_UPDATE_ROLLBACK"

type Trial struct {
	executable string
	entry      string
	target     string
	snapshot   string
	database   string
	cleanupPair
}

func trial(staged, target, database string) *Trial {
	return &Trial{executable: staged, target: target, database: database, snapshot: database + filepath.Base(staged)}
}

// 在线更新只支持固定安装路径. 通过独立文件锁保护下载、试运行和启动清理,
// 配置命令与关机记录通过 SQLite 写事务协调, 只需确认安装目录已落盘.
func LockService() (*os.File, error) {
	if os.Getenv(trialKey) != "1" && !running(installedPath()) {
		return nil, nil
	}
	return rebootlock.Exclusive("/var/run/capybara-update.lock")
}

func SyncInstalled() error {
	if path := installedPath(); running(path) {
		return syncParent(path)
	}
	return nil
}

func BeginTrial(database string) (*Trial, error) {
	return beginTrial(database, layout.Bin, layout.Program)
}

func beginTrial(database, entry, program string) (*Trial, error) {
	if os.Getenv(trialKey) != "1" {
		return nil, nil
	}
	os.Unsetenv(trialKey)
	target := installationPath(entry, program)
	exe, err := os.Executable()
	if err != nil || target == "" || filepath.Dir(exe) != filepath.Dir(target) ||
		!candidateName(filepath.Base(exe)) || !running(exe) {
		return nil, errInstall
	}
	t := trial(exe, target, database)
	t.entry = entry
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

// 试运行继承停机前的登记, 在打开 SQLite 前独占发布进度标记.
func (t *Trial) mark() error {
	p, err := loadPair(t.database, t.target, filepath.Base(t.executable))
	if err != nil {
		return err
	}
	if p.marker.path != t.snapshot || p.candidate.path != t.executable || p.candidate.id.Mode != 0755 ||
		p.marker.id.Digest == "" || p.candidate.id.Digest == "" || p.candidate.verify() != nil || p.marker.verify() != nil {
		return ErrVerification
	}
	t.original = p.original
	if !t.originalInstalled() {
		return ErrVerification
	}
	if err := syncParent(t.executable); err != nil {
		return err
	}
	if p.receipt.check() != nil || p.marker.check() != nil || p.candidate.check() != nil {
		return ErrVerification
	}
	pending := t.snapshot + pendingSuffix
	if err := atomicfile.RenameNew(t.snapshot, pending); err != nil {
		return err
	}
	t.snapshot = pending
	p.marker.path = pending
	t.cleanupPair = p
	return syncParent(t.snapshot)
}

func (t *Trial) originalInstalled() bool {
	// 等待快照和启动检查时管理员可能更改入口. 交接前重新核对链接和原程序.
	if t.entry != "" && installationPath(t.entry, t.target) != t.target {
		return false
	}
	info, err := os.Lstat(t.target)
	return err == nil && owned(info) && t.original.id == identify(info)
}

// 程序切换是升级的分界点. rename 成功后即使同步失败也应由固定路径上的
// 程序重新启动, 数据库此时仍可回滚. 同步成功后才允许提交 SQLite 迁移.
func (t *Trial) Activate() error {
	if t == nil {
		return nil
	}
	// 试运行期间外部替换的程序或快照由管理员处理. 此处所有文件都必须存在.
	if t.receipt.verify() != nil || t.marker.verify() != nil || t.candidate.verify() != nil ||
		t.candidate.path != t.executable || t.receipt.check() != nil || t.marker.check() != nil ||
		!t.originalInstalled() || t.candidate.check() != nil {
		return ErrVerification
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
	f, err := t.original.verified()
	if err != nil {
		return err
	}
	defer f.Close()
	if !t.originalInstalled() {
		return ErrVerification
	}
	// 清理失败时仍启动原版, 留给下次启动重试.
	_ = t.cleanup()
	return syscall.Exec("/proc/self/fd/"+strconv.Itoa(int(f.Fd())), os.Args, append(os.Environ(), rolledBack+"=1"))
}

func syncParent(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
