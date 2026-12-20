package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// 文件名仅定位操作. 设备号和 inode 绑定创建时打开的文件, 完整写入后再绑定内容和属性.
type fileID struct {
	Device, Inode  uint64
	Mode           os.FileMode
	Size, Modified int64
	Digest         string
}

func identify(info os.FileInfo) fileID {
	stat := info.Sys().(*syscall.Stat_t)
	return fileID{
		Device: uint64(stat.Dev), Inode: uint64(stat.Ino), Mode: info.Mode(),
		Size: info.Size(), Modified: info.ModTime().UnixNano(),
	}
}

func owned(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && stat.Nlink == 1 && stat.Uid == uint32(os.Geteuid())
}

type cleanupFile struct {
	path string
	id   fileID
}

// 从创建时持有的描述符取身份. 下载、快照尚在写入时只允许回收原来的临时文件.
func trackOpen(f *os.File, digest string) (cleanupFile, error) {
	info, err := f.Stat()
	if err != nil {
		return cleanupFile{}, err
	}
	if !owned(info) || info.Mode() != 0600 && info.Mode() != 0755 {
		return cleanupFile{}, ErrCleanupConflict
	}
	id := identify(info)
	id.Digest = digest
	return cleanupFile{path: f.Name(), id: id}, nil
}

func (f cleanupFile) matches(info os.FileInfo) bool {
	if !owned(info) {
		return false
	}
	now := identify(info)
	if f.id.Digest == "" {
		return f.id.Device == now.Device && f.id.Inode == now.Inode && now.Mode == f.id.Mode
	}
	now.Digest = f.id.Digest
	return f.id == now
}

// 保留打开的描述符供版本探测和 exec 使用, 防止核对后再次按名称打开另一个程序.
func (f cleanupFile) verified() (*os.File, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	handle, err := os.OpenFile(f.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := handle.Stat()
	if err == nil && !f.matches(info) {
		err = ErrCleanupConflict
	}
	if err == nil && f.id.Digest != "" {
		var digest string
		digest, err = hashFile(handle, info.Size())
		if err == nil && digest != f.id.Digest {
			err = ErrCleanupConflict
		}
	}
	if err == nil {
		err = f.check()
	}
	if err != nil {
		handle.Close()
		return nil, err
	}
	return handle, nil
}

func hashFile(file *os.File, size int64) (string, error) {
	hash := sha256.New()
	n, err := io.Copy(hash, io.NewSectionReader(file, 0, size))
	if err != nil {
		return "", err
	}
	if n != size {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (f cleanupFile) check() error {
	info, err := os.Lstat(f.path)
	if err != nil {
		return err
	}
	if !f.matches(info) {
		return ErrCleanupConflict
	}
	return nil
}

func (f cleanupFile) verify() error {
	h, err := f.verified()
	if err != nil {
		return err
	}
	return h.Close()
}

// 父目录离线时保留身份和重试机会. 真正缺失的文件才视为已清理.
func (f cleanupFile) optional() error {
	if f.path == "" || f.id == (fileID{}) {
		return nil
	}
	err := f.verify()
	if errors.Is(err, os.ErrNotExist) {
		_, err = os.Stat(filepath.Dir(f.path))
	}
	return err
}
