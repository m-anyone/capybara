package update

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// ErrCleanupConflict 表示原路径上的文件已被更改, 需要管理员核对.
var ErrCleanupConflict = errors.New("update: cleanup file changed")

type cleanupFile struct {
	path string
	info os.FileInfo
}

func owned(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return stat.Nlink == 1 && stat.Uid == uint32(os.Geteuid())
}

// 只在扫描和试运行交接时登记清理对象. 后台重试始终沿用当时的身份和权限.
func trackFile(path string, modes ...os.FileMode) cleanupFile {
	info, err := os.Lstat(path)
	if err != nil || !slices.Contains(modes, info.Mode()) || !owned(info) {
		return cleanupFile{}
	}
	return cleanupFile{path, info}
}

func (f *cleanupFile) check() error {
	if f.info == nil {
		return nil
	}
	info, err := os.Lstat(f.path)
	if os.IsNotExist(err) {
		// 上级目录暂时不可用时, 保留这项清理的原始身份.
		if _, err := os.Stat(filepath.Dir(f.path)); err != nil {
			return err
		}
		f.info = nil
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(f.info, info) || !owned(info) || info.Mode() != f.info.Mode() ||
		info.Size() != f.info.Size() || !info.ModTime().Equal(f.info.ModTime()) {
		return ErrCleanupConflict
	}
	return nil
}

func (f *cleanupFile) remove() error {
	if err := f.check(); err != nil || f.info == nil {
		return err
	}
	if err := discard(f.path); err != nil {
		return err
	}
	f.info = nil
	return nil
}

type cleanupPair struct {
	marker, candidate cleanupFile
}

// 先核对配对文件, 再移除快照并同步目录, 最后删除候选文件.
// 已删除的文件只保留待同步的目录路径, 重试时同名新文件归新操作所有.
func (p *cleanupPair) cleanup() error {
	if p.marker.path != "" {
		if err := p.candidate.check(); err != nil {
			return err
		}
		if err := p.marker.remove(); err != nil {
			return err
		}
		if err := syncParent(p.marker.path); err != nil {
			return err
		}
		p.marker = cleanupFile{}
	}
	return p.candidate.remove()
}
