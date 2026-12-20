package store

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"capybara/internal/diagnostics"
)

// 只暂存已认证会话的摘要和最近访问秒数. 每次请求仍会核对数据库里的会话.
type sessionActivity struct {
	mu      sync.Mutex
	pending map[[32]byte]int64
	retryAt time.Time
	delay   time.Duration
}

// 所有会话共用一个 SQLite 连接. 持锁合并各浏览器的重试, 每次故障只记录一次告警.
func (a *sessionActivity) renewalFailed(ctx context.Context, now time.Time) {
	if a.delay == 0 {
		diagnostics.Warn(ctx, "auth.renew", "retry", diagnostics.Reason("database"))
		a.delay = 5 * time.Second
	} else {
		a.delay = min(2*a.delay, time.Minute)
	}
	a.retryAt = now.Add(a.delay)
}

func (a *sessionActivity) renewalSucceeded(ctx context.Context) {
	if a.delay != 0 {
		a.delay = 0
		a.retryAt = time.Time{}
		diagnostics.Info(ctx, "auth.renew", "recovered")
	}
}

// 只向前更新现有记录的访问时间, 防止迟到的写入恢复已退出的会话.
const renewSession = `UPDATE sessions SET last_access_at=?1 WHERE id_hash=?2 AND last_access_at<?1`

func (s *Store) recordAccess(ctx context.Context, key [32]byte, session sessionTimes) error {
	now := session.now.Unix()
	// 合并自动刷新产生的写入. 距离上次落盘达到 5 分钟或一半闲置时长时立即持久化.
	// 退避结束后由下一次有效访问尝试写入, 空闲期间保持原到期时间.
	if s.sessions.delay != 0 || now-session.saved >= min(int64(5*time.Minute/time.Second), session.ttl/2) {
		result, err := s.db.ExecContext(ctx, renewSession, now, key[:])
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return sql.ErrNoRows
		}
		delete(s.sessions.pending, key)
		s.sessions.renewalSucceeded(ctx)
		return nil
	}
	if s.sessions.pending == nil {
		s.sessions.pending = make(map[[32]byte]int64)
	}
	s.sessions.pending[key] = now
	return nil
}

func (a *sessionActivity) save(ctx context.Context, tx *sql.Tx) error {
	for key, last := range a.pending {
		if _, err := tx.ExecContext(ctx, renewSession, last, key[:]); err != nil {
			return err
		}
	}
	return nil
}

// MaintainSessions 在服务启动和定时维护时调用. 空闲时只检查到期索引.
func (s *Store) MaintainSessions(ctx context.Context) error {
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	now := s.now()
	if len(s.sessions.pending) == 0 {
		var expired bool
		err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions WHERE expires_at<=?)", now.Unix()).Scan(&expired)
		if err != nil || !expired {
			return err
		}
	} else if now.Before(s.sessions.retryAt) {
		return nil
	}
	err := s.saveSessionsLocked(ctx, now.Unix())
	if err != nil && len(s.sessions.pending) > 0 && ctx.Err() == nil {
		s.sessions.renewalFailed(ctx, s.now())
	}
	return err
}

func (s *Store) flushSessions(ctx context.Context) error {
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	if len(s.sessions.pending) == 0 {
		return nil
	}
	return s.saveSessionsLocked(ctx, s.now().Unix())
}

func (s *Store) saveSessionsLocked(ctx context.Context, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 先保存最后访问, 再按新到期时间清理. 事务失败时保留待写记录, 下次维护继续处理.
	if err := s.sessions.save(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at<=?", now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(s.sessions.pending) > 0 {
		clear(s.sessions.pending)
		s.sessions.renewalSucceeded(ctx)
	}
	return nil
}
