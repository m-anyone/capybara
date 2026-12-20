package store

import (
	"context"
	"os"
	"syscall"
)

// 调用方独占创建并登记快照文件. SQLite 使用路径打开文件, 写入前后均核对原始描述符.
func (s *Store) Snapshot(ctx context.Context, file *os.File) error {
	if err := s.flushSessions(ctx); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode() != 0600 || info.Size() != 0 {
		return os.ErrInvalid
	}
	check := func(empty bool) error {
		current, err := os.Lstat(file.Name())
		if err != nil {
			return err
		}
		stat := current.Sys().(*syscall.Stat_t)
		if !os.SameFile(info, current) || current.Mode() != 0600 || stat.Nlink != 1 ||
			stat.Uid != uint32(os.Geteuid()) || empty && current.Size() != 0 {
			return os.ErrInvalid
		}
		return nil
	}
	if err := check(true); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", file.Name()); err != nil {
		return err
	}
	return check(false)
}
