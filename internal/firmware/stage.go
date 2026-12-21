package firmware

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"capybara/internal/rebootlock"
)

const (
	stagePrefix = "capybara-firmware-"
	stageLock   = ".capybara-firmware-v1"
)

func enoughSpace(dir string, required int64) bool {
	var info syscall.Statfs_t
	return syscall.Statfs(dir, &info) == nil &&
		int64(info.Bavail)*int64(info.Bsize) >= required+(4<<20)
}

func privateDir(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm() == 0700 &&
		info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

// 只回收本次开机内被中断的私有下载. 正在下载或等待安装确认的目录由文件锁保护.
func reclaim(tmp string) {
	entries, _ := os.ReadDir(tmp)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), stagePrefix) {
			continue
		}
		dir := filepath.Join(tmp, entry.Name())
		marker := filepath.Join(dir, stageLock)
		if !privateDir(dir) {
			continue
		}
		if _, err := os.Lstat(marker); err != nil {
			continue
		}
		lock, err := rebootlock.Exclusive(marker)
		if err != nil {
			continue
		}
		if abandoned(tmp, dir) {
			unlinkResize(dir)
			os.RemoveAll(dir)
		}
		lock.Close()
	}
}

// 在创建占位与启动 sysupgrade 之间中断时, 仅回收属于自己的空文件.
// 正在写入和已经交给系统的备份随 OpenWrt 重启清理.
func abandoned(tmp, dir string) bool {
	marker, err := os.Lstat(filepath.Join(dir, "handoff"))
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if !marker.Mode().IsRegular() || marker.Size() != 0 {
		return false
	}
	init, err := os.Readlink(filepath.Join(tmp, "../proc/1/exe"))
	if err != nil || filepath.Base(init) != "procd" {
		return false
	}
	target := filepath.Join(tmp, "sysupgrade.tgz")
	info, err := os.Lstat(target)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return !os.SameFile(marker, info) || os.Remove(target) == nil
}

func (c *Client) stage() (Image, error) {
	tmp := filepath.Join(c.root, "/tmp")
	reclaim(tmp)
	if !enoughSpace(tmp, 0) {
		return Image{}, errSpace
	}
	dir, err := os.MkdirTemp(tmp, stagePrefix)
	if err != nil {
		return Image{}, errStorage
	}
	lock, err := rebootlock.Exclusive(filepath.Join(dir, stageLock))
	if err != nil {
		os.Remove(dir)
		return Image{}, errStorage
	}
	return Image{path: filepath.Join(dir, "firmware.bin"), lock: lock}, nil
}

func (c *Client) Cleanup(image Image) {
	if image.lock == nil {
		return
	}
	defer image.lock.Close()
	dir := filepath.Dir(image.path)
	original, err := image.lock.Stat()
	current, statErr := os.Lstat(filepath.Join(dir, stageLock))
	if err == nil && statErr == nil && os.SameFile(original, current) && privateDir(dir) {
		unlinkResize(dir)
		os.RemoveAll(dir)
	}
}
