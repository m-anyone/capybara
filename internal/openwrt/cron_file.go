package openwrt

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const (
	RootCrontabPath = "/etc/crontabs/root"
	// MaxCrontabBytes 统一限制系统任务表与备份迁移后的文件大小.
	MaxCrontabBytes = maxResponse
)

type cronFile struct {
	body   string
	exists bool
}

func readCronFile(path string) (cronFile, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return cronFile{}, nil
	}
	if err != nil {
		return cronFile{}, errUnavailable
	}
	defer f.Close()
	info, err := f.Stat()
	// crond 只接收自身用户拥有的任务表. 检查文件类型与写权限, 防止替换外部管理的链接.
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return cronFile{}, ErrCronConflict
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxCrontabBytes+1))
	if err != nil || len(data) > MaxCrontabBytes {
		return cronFile{}, errUnavailable
	}
	return cronFile{string(data), true}, nil
}

// 同目录写入私有临时文件, 检查磁盘仍是原版本后原子替换. 回滚也核对版本以保护并发编辑.
func replaceCronFile(path string, previous, next cronFile) error {
	var name string
	if next.exists {
		if len(next.body) > MaxCrontabBytes {
			return errUnavailable
		}
		tmp, err := os.CreateTemp(filepath.Dir(path), ".capybara-reboot-*")
		if err != nil {
			return errUnavailable
		}
		name = tmp.Name()
		defer os.Remove(name)
		if _, err = tmp.WriteString(next.body); err == nil {
			err = tmp.Sync()
		}
		if closeErr := tmp.Close(); err != nil || closeErr != nil {
			return errUnavailable
		}
	}
	now, err := readCronFile(path)
	if err != nil {
		return err
	}
	if now != previous {
		return ErrCronConflict
	}
	if !next.exists {
		return os.Remove(path)
	}
	return os.Rename(name, path)
}
