package store

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"
)

// Cookie 是随机密钥. 数据库中仅保存其摘要和与 root 凭据版本绑定的校验值.
func accountTag(id string, version [32]byte) []byte {
	mac := hmac.New(sha256.New, []byte(id))
	mac.Write(version[:])
	return mac.Sum(nil)
}

// 登录时续存近期访问, 清理过期记录并替换当前浏览器的旧会话. 其他设备独立保留.
func (s *Store) Create(ctx context.Context, old string, version [32]byte) (string, time.Duration, error) {
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	cfg, err := settings(ctx, tx)
	if err != nil {
		return "", 0, err
	}
	now := s.now().Unix()
	if err := s.sessions.save(ctx, tx); err != nil {
		return "", 0, err
	}
	previous := sha256.Sum256([]byte(old))
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at<=? OR id_hash=?", now, previous[:]); err != nil {
		return "", 0, err
	}
	id := rand.Text()
	key := sha256.Sum256([]byte(id))
	_, err = tx.ExecContext(ctx, "INSERT INTO sessions (id_hash, account_tag, last_access_at, idle_seconds) VALUES (?,?,?,?)",
		key[:], accountTag(id, version), now, int64(cfg.SessionTTL/time.Second))
	if err != nil {
		return "", 0, err
	}
	if err := tx.Commit(); err != nil {
		return "", 0, err
	}
	// 登录事务已写入新会话和此前待保存的访问, 新登录可立即使用.
	clear(s.sessions.pending)
	s.sessions.renewalSucceeded(ctx)
	return id, cfg.SessionTTL, nil
}

// ErrSessionRenewal 表示身份和有效期均已核实, 仅续期写入暂时不可用.
var ErrSessionRenewal = errors.New("session renewal unavailable")

// Access 验证持久记录和当前 root 凭据, 续期成功时返回浏览器应使用的完整闲置时长.
func (s *Store) Access(ctx context.Context, id string, version [32]byte) (time.Duration, error) {
	if id == "" {
		return 0, nil
	}
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	key := sha256.Sum256([]byte(id))
	tag := accountTag(id, version)
	session, err := s.validateSessionLocked(ctx, key, tag)
	if err != nil || session.ttl == 0 {
		return 0, err
	}
	if s.sessions.delay != 0 && (session.now.Before(s.sessions.retryAt) || session.now.Unix() == session.last) {
		return 0, ErrSessionRenewal
	}
	if session.now.Unix() > session.last {
		if err := s.recordAccess(ctx, key, session); err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			// SQLite 等待写锁时会话可能已到期或被其他进程撤销. 再核对一次才允许查询.
			current, err := s.validateSessionLocked(ctx, key, tag)
			if err != nil || current.ttl == 0 {
				return 0, err
			}
			s.sessions.renewalFailed(ctx, current.now)
			return 0, ErrSessionRenewal
		}
	}
	return time.Duration(session.ttl) * time.Second, nil
}

type sessionTimes struct {
	saved, last, ttl int64
	now              time.Time
}

func (s *Store) validateSessionLocked(ctx context.Context, key [32]byte, expected []byte) (sessionTimes, error) {
	var tag []byte
	var times sessionTimes
	err := s.db.QueryRowContext(ctx, "SELECT account_tag, last_access_at, idle_seconds FROM sessions WHERE id_hash=?", key[:]).Scan(&tag, &times.saved, &times.ttl)
	if errors.Is(err, sql.ErrNoRows) {
		delete(s.sessions.pending, key)
		return sessionTimes{}, nil
	}
	if err != nil {
		return sessionTimes{}, err
	}
	// 高频请求按最近一次已验证的访问时间判定过期, 包括尚待批量保存的访问.
	times.last = max(times.saved, s.sessions.pending[key])
	times.now = s.now()
	now := times.now.Unix()
	if now < times.last || now-times.last >= times.ttl || !hmac.Equal(tag, expected) {
		return sessionTimes{}, s.revokeLocked(ctx, key)
	}
	return times, nil
}

func (s *Store) Revoke(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	return s.revokeLocked(ctx, sha256.Sum256([]byte(id)))
}

func (s *Store) revokeLocked(ctx context.Context, key [32]byte) error {
	delete(s.sessions.pending, key)
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id_hash=?", key[:])
	return err
}
