package rebootlock

import (
	"os"
	"strconv"
	"syscall"
)

const inheritedFD = "CAPYBARA_REBOOT_LOCK_FD"

// Transition 保护启动迁移和在线更新中的数据库快照、进程交接与失败恢复.
type Transition struct {
	Path string
	file *os.File
}

func (t *Transition) Begin() error {
	if t.file != nil {
		return nil
	}
	file, err := Activity(t.Path)
	if err != nil {
		return err
	}
	t.file = file
	// 新版本拿到自己的共享锁后才关闭上个进程传来的同文件描述符.
	if raw := os.Getenv(inheritedFD); raw != "" {
		os.Unsetenv(inheritedFD)
		fd, err := strconv.Atoi(raw)
		var old, current syscall.Stat_t
		if err == nil && fd > 2 && fd != int(file.Fd()) && syscall.Fstat(fd, &old) == nil &&
			syscall.Fstat(int(file.Fd()), &current) == nil && old.Dev == current.Dev && old.Ino == current.Ino {
			syscall.Close(fd)
		}
	}
	return nil
}

func (t *Transition) End() {
	if t.file != nil {
		t.file.Close()
		t.file = nil
	}
}

// Handoff 仅在服务已停止接收请求后调用. dup 的副本跨 exec 保留, 执行失败则原地清理.
func (t *Transition) Handoff(exec func() error) error {
	if t.file == nil {
		return os.ErrClosed
	}
	fd, err := syscall.Dup(int(t.file.Fd()))
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err := os.Setenv(inheritedFD, strconv.Itoa(fd)); err != nil {
		return err
	}
	defer os.Unsetenv(inheritedFD)
	return exec()
}
