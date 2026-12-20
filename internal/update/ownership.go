package update

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"capybara/internal/atomicfile"
)

const ownerSuffix = ".owner"

// 记录只保留文件身份. 恢复时由固定目录、数据库路径和候选名推导所有清理路径.
type ownership struct {
	Name                          string
	Device, Inode                 uint64
	Candidate, Snapshot, Original fileID
}

func (o ownership) encode() ([]byte, error) {
	data, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	return append(digest[:], data...), nil
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// 在写入大文件前登记打开的文件, 完成后用完整属性和摘要原子更新同一份小记录.
func (p *cleanupPair) save(path string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".capybara-owner-*")
	if err != nil {
		return err
	}
	defer tmp.Close()
	record, err := trackOpen(tmp, "")
	if err != nil {
		return err
	}
	defer func() {
		if record.path == tmp.Name() && record.check() == nil {
			_ = os.Remove(record.path)
		}
	}()
	o := ownership{filepath.Base(p.candidate.path), record.id.Device, record.id.Inode, p.candidate.id, p.marker.id, p.original.id}
	data, err := o.encode()
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	record, err = trackOpen(tmp, digestOf(data))
	if err != nil {
		return err
	}
	if err := record.check(); err != nil {
		return err
	}
	if p.receipt.path == "" {
		err = atomicfile.RenameNew(record.path, path)
	} else if p.receipt.path != path {
		return ErrCleanupConflict
	} else if err = p.receipt.verify(); err == nil {
		err = os.Rename(record.path, path)
	}
	if err != nil {
		return err
	}
	record.path = path
	p.receipt = record
	return syncParent(path)
}

func loadPair(db, target, name string) (cleanupPair, error) {
	if !candidateName(name) {
		return cleanupPair{}, ErrCleanupConflict
	}
	snapshot := db + name
	path := snapshot + ownerSuffix
	info, err := os.Lstat(path)
	if err != nil {
		return cleanupPair{}, err
	}
	if !owned(info) || info.Mode() != 0600 || info.Size() > 2048 {
		return cleanupPair{}, ErrCleanupConflict
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return cleanupPair{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 2049))
	if err != nil {
		return cleanupPair{}, err
	}
	record, err := trackOpen(f, digestOf(data))
	if err != nil {
		return cleanupPair{}, err
	}
	var o ownership
	if len(data) <= sha256.Size || len(data) > 2048 || json.Unmarshal(data[sha256.Size:], &o) != nil {
		return cleanupPair{}, ErrCleanupConflict
	}
	want, err := o.encode()
	if err != nil || record.id.Mode != 0600 || !bytes.Equal(data, want) || o.Name != name || o.Device != record.id.Device ||
		o.Inode != record.id.Inode || o.Candidate.Inode == 0 || o.Candidate.Mode != 0600 && o.Candidate.Mode != 0755 {
		return cleanupPair{}, ErrCleanupConflict
	}
	if err := record.check(); err != nil {
		return cleanupPair{}, err
	}
	p := cleanupPair{receipt: record, candidate: cleanupFile{filepath.Join(filepath.Dir(target), name), o.Candidate}, original: cleanupFile{target, o.Original}}
	// 已封存的下载在登记摘要后才添加执行权限. 此时中断, 两种权限都须匹配原文件及其完整摘要.
	if o.Snapshot == (fileID{}) && o.Candidate.Mode == 0600 && o.Candidate.Digest != "" {
		if current, err := os.Lstat(p.candidate.path); err == nil && current.Mode() == 0755 {
			p.candidate.id.Mode = 0755
		}
	}
	if o.Snapshot != (fileID{}) {
		if o.Snapshot.Mode != 0600 {
			return cleanupPair{}, ErrCleanupConflict
		}
		// .pending 与原名只允许存在一个. 启动检查失败时保留两处供管理员核对.
		if _, err := os.Lstat(snapshot + pendingSuffix); err == nil {
			if !absent(snapshot) {
				return cleanupPair{}, ErrCleanupConflict
			}
			snapshot += pendingSuffix
		} else if !errors.Is(err, os.ErrNotExist) {
			return cleanupPair{}, err
		}
		p.marker = cleanupFile{snapshot, o.Snapshot}
	}
	return p, nil
}
