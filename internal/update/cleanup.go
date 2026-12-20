package update

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrCleanupConflict 表示原路径上的文件已被更改, 需要管理员核对.
var ErrCleanupConflict = errors.New("update: cleanup file changed")

type cleanupPair struct {
	receipt, marker, candidate, original cleanupFile
}

// 成功移除后只重试目录同步. 即使名称被重复使用, 后续清理也保留新文件.
func (f *cleanupFile) remove() error {
	if f.path == "" {
		return nil
	}
	if f.id != (fileID{}) {
		if err := f.verify(); err == nil {
			if err := os.Remove(f.path); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		} else if _, err := os.Stat(filepath.Dir(f.path)); err != nil {
			return err
		}
		f.id = fileID{}
	}
	if err := syncParent(f.path); err != nil {
		return err
	}
	*f = cleanupFile{}
	return nil
}

// 管理员已经移走整组文件时结束重试. 只缺归属记录时保留其余文件.
func (p *cleanupPair) checkReceipt() error {
	if err := p.receipt.verify(); !os.IsNotExist(err) {
		return err
	}
	for _, f := range []cleanupFile{p.receipt, p.marker, p.candidate} {
		if f.path == "" {
			continue
		}
		if _, err := os.Stat(filepath.Dir(f.path)); err != nil {
			return err
		}
		if !absent(f.path) {
			return ErrCleanupConflict
		}
	}
	*p = cleanupPair{}
	return nil
}

// 同组文件在首次删除前一起核对. 快照和候选文件所在目录均同步后才清除归属记录.
func (p *cleanupPair) cleanup() error {
	if p.receipt.id != (fileID{}) && (p.marker.path != "" || p.candidate.path != "") {
		if err := p.checkReceipt(); err != nil {
			return err
		}
	}
	if p.marker.path != "" {
		if err := p.candidate.optional(); err != nil {
			return err
		}
		// 标记仍在但候选已消失时, 必须核实它确实已切换到安装路径.
		if p.candidate.path != "" && absent(p.candidate.path) && !absent(p.marker.path) {
			fixed := cleanupFile{p.original.path, p.candidate.id}
			if !strings.HasSuffix(p.marker.path, pendingSuffix) || fixed.verify() != nil {
				return ErrCleanupConflict
			}
			p.candidate = cleanupFile{}
		}
		if err := p.marker.remove(); err != nil {
			return err
		}
	}
	if err := p.candidate.remove(); err != nil {
		return err
	}
	return p.receipt.remove()
}
