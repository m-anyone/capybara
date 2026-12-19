package update

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const pendingSuffix = ".pending"

// CreateTemp 生成十进制后缀. 同时识别上一版交接给新版的候选文件.
var candidateName = regexp.MustCompile("^" + regexp.QuoteMeta(stagingPrefix) + "(v1-)?[0-9]{1,10}$").MatchString

func ownedFile(path string, mode os.FileMode) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != mode {
		return false
	}
	stat := info.Sys().(*syscall.Stat_t)
	return stat.Nlink == 1 && stat.Uid == uint32(os.Geteuid())
}

func absent(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

type Recovery struct {
	pending           []*Trial
	downloads         []string
	Resumed, Reverted bool
}

// 正式程序持有实例锁, 在新事务开始前确认安装目录已同步. SQLite 会先回滚中断的
// 事务, 再按当前程序的版本执行迁移. 快照只用于判断进度, 主库始终由 SQLite 维护.
func Recover(database string) (*Recovery, error) {
	if !running(installed) {
		return nil, nil
	}
	return recoverAt(database, installed)
}

func recoverAt(database, target string) (*Recovery, error) {
	if err := syncParent(target); err != nil {
		return nil, err
	}
	r := new(Recovery)
	entries, err := os.ReadDir(filepath.Dir(database))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	base := filepath.Base(database)
	paired := make(map[string]bool)
	for _, entry := range entries {
		name, ok := strings.CutPrefix(entry.Name(), base)
		if !ok {
			continue
		}
		name, pending := strings.CutSuffix(name, pendingSuffix)
		if !candidateName(name) {
			continue
		}
		paired[name] = true
		t := trial(filepath.Join(filepath.Dir(target), name), target, database)
		if pending {
			t.snapshot += pendingSuffix
		}
		if !ownedFile(t.snapshot, 0600) {
			continue
		}
		switch {
		case ownedFile(t.executable, 0755):
			r.Reverted = true
		case pending && absent(t.executable):
			r.Resumed = true
			t.executable = ""
		default:
			continue
		}
		r.pending = append(r.pending, t)
	}
	// 下载或生成快照时也可能断电. 仅回收新版预留名称、权限和属主匹配的临时文件.
	entries, err = os.ReadDir(filepath.Dir(target))
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !paired[name] && strings.HasPrefix(name, downloadPrefix) && candidateName(name) {
			r.downloads = append(r.downloads, filepath.Join(filepath.Dir(target), name))
		}
	}
	return r, nil
}

// 先移除进度标记并同步目录, 再删除未启用的候选程序. 中途再次断电仍能区分新旧版本.
func (t *Trial) cleanup() error {
	if !ownedFile(t.snapshot, 0600) && !absent(t.snapshot) {
		return errInstall
	}
	if err := discard(t.snapshot); err != nil {
		return err
	}
	if err := syncParent(t.snapshot); err != nil {
		return err
	}
	if t.executable != "" {
		return discardDownload(t.executable)
	}
	return nil
}

func discard(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func discardDownload(path string) error {
	if ownedFile(path, 0755) || ownedFile(path, 0600) {
		return discard(path)
	}
	return nil
}

// 仅在持有实例锁且当前程序提交数据库成功后清理, 清理异常保留到下次启动重试.
func (r *Recovery) Finish(t *Trial) error {
	if t != nil {
		return t.cleanup()
	}
	if r == nil {
		return nil
	}
	var err error
	for _, tx := range r.pending {
		err = errors.Join(err, tx.cleanup())
	}
	if err != nil {
		return err
	}
	for _, path := range r.downloads {
		err = errors.Join(err, discardDownload(path))
	}
	return err
}
