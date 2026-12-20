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
	clear(s.sessions.pending)
	return id, cfg.SessionTTL, nil
}

// Access 验证持久记录和当前 root 凭据, 成功时返回浏览器应使用的完整闲置时长.
func (s *Store) Access(ctx context.Context, id string, version [32]byte) (time.Duration, error) {
	if id == "" {
		return 0, nil
	}
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	key := sha256.Sum256([]byte(id))
	var tag []byte
	var saved, ttl int64
	err := s.db.QueryRowContext(ctx, "SELECT account_tag, last_access_at, idle_seconds FROM sessions WHERE id_hash=?", key[:]).Scan(&tag, &saved, &ttl)
	if errors.Is(err, sql.ErrNoRows) {
		delete(s.sessions.pending, key)
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// 高频请求按最近一次已验证的访问时间判定过期, 包括尚待批量保存的访问.
	last := max(saved, s.sessions.pending[key])
	now := s.now().Unix()
	if now < last || now-last >= ttl || !hmac.Equal(tag, accountTag(id, version)) {
		return 0, s.revokeLocked(ctx, key)
	}
	if now > last {
		if err := s.recordAccess(ctx, key, saved, now, ttl); err != nil {
			return 0, err
		}
	}
	return time.Duration(ttl) * time.Second, nil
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
