// Package rebootlock 在卡皮巴拉写操作和 OpenWrt 独立执行的重启任务之间协调文件锁.
package rebootlock

import (
	"errors"
	"os"
	"syscall"
)

// /var/run 由 root 管理, 位于内存文件系统. 锁文件保留原 inode, 关闭描述符即释放锁.
const Path = "/var/run/capybara-reboot.lock"

var ErrBusy = errors.New("rebootlock: system busy")

// 关键操作可以并行持有共享锁. 两种重启都必须即时取得独占锁, 避免排队补执行.
func Activity(path string) (*os.File, error) { return guarded(path, syscall.LOCK_SH) }
func Reboot(path string) (*os.File, error)   { return guarded(path, syscall.LOCK_EX) }

// 拿锁后再读同一文件的重启标记. 重启命令返回到停服之间, 其他进程也能看到保护状态.
func guarded(path string, mode int) (*os.File, error) {
	f, err := acquire(path, mode)
	if err != nil {
		return nil, err
	}
	if err := checkPending(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// 独立的服务实例锁也使用相同的文件校验和非阻塞独占语义.
func Exclusive(path string) (*os.File, error) { return acquire(path, syscall.LOCK_EX) }

func acquire(path string, mode int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Sys().(*syscall.Stat_t).Nlink != 1) {
		err = os.ErrPermission
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB)
	}
	if err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return f, nil
}
