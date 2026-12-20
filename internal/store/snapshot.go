package store

import (
	"context"
	"os"
)

// 服务已停止接收请求. 由 SQLite 生成完整快照, 兼作跨进程升级进度标记.
func (s *Store) Snapshot(ctx context.Context, path string) error {
	// 在线更新快照包含停服前的最后一次会话访问.
	if err := s.flushSessions(ctx); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = s.db.ExecContext(ctx, "VACUUM INTO ?", path); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
