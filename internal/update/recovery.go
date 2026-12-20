package update

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const pendingSuffix = ".pending"

// CreateTemp 生成十进制后缀. 同时识别上一版交接给新版的候选文件.
var candidateName = regexp.MustCompile("^" + regexp.QuoteMeta(stagingPrefix) + "(v1-)?[0-9]{1,10}$").MatchString

func absent(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

type Recovery struct {
	pending           []cleanupPair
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
		marker := trackFile(filepath.Join(filepath.Dir(database), entry.Name()), 0600)
		if marker.info == nil {
			continue
		}
		path := filepath.Join(filepath.Dir(target), name)
		candidate := trackFile(path, 0755)
		switch {
		case candidate.info != nil:
			r.Reverted = true
		case pending && absent(path):
			r.Resumed = true
		default:
			continue
		}
		r.pending = append(r.pending, cleanupPair{marker: marker, candidate: candidate})
	}
	// 下载或生成快照时也可能断电. 仅回收新版预留名称、权限和属主匹配的临时文件.
	entries, err = os.ReadDir(filepath.Dir(target))
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !paired[name] && strings.HasPrefix(name, downloadPrefix) && candidateName(name) {
			file := trackFile(filepath.Join(filepath.Dir(target), name), 0600, 0755)
			if file.info != nil {
				r.pending = append(r.pending, cleanupPair{candidate: file})
			}
		}
	}
	return r, nil
}

func discard(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// 持有实例锁并提交数据库后串行调用. 每轮只保留失败项, 临时故障优先于人工冲突.
func (r *Recovery) Finish(t *Trial) error {
	if t != nil {
		return t.cleanup()
	}
	if r == nil {
		return nil
	}
	var result error
	left := r.pending[:0]
	for _, item := range r.pending {
		if err := item.cleanup(); err != nil {
			left = append(left, item)
			if result == nil || errors.Is(result, ErrCleanupConflict) {
				result = err
			}
		}
	}
	clear(r.pending[len(left):])
	r.pending = left
	return result
}
