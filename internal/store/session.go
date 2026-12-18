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

var ErrSessionLimit = errors.New("session limit reached")

// Cookie 是随机密钥. 数据库中仅保存其摘要和与 root 凭据版本绑定的校验值.
func accountTag(id string, version [32]byte) []byte {
	mac := hmac.New(sha256.New, []byte(id))
	mac.Write(version[:])
	return mac.Sum(nil)
}

// 登录时才清理失效记录. 替换旧会话, 检查容量和插入新会话在同一事务内完成.
func (s *Store) Create(ctx context.Context, old string, version [32]byte) (string, time.Duration, error) {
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
	previous := sha256.Sum256([]byte(old))
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at<=? OR id_hash=?", now, previous[:]); err != nil {
		return "", 0, err
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions").Scan(&count); err != nil {
		return "", 0, err
	}
	if count >= cfg.MaxSessions {
		return "", 0, ErrSessionLimit
	}

	id := rand.Text()
	key := sha256.Sum256([]byte(id))
	_, err = tx.ExecContext(ctx, "INSERT INTO sessions (id_hash, account_tag, created_at, expires_at) VALUES (?,?,?,?)",
		key[:], accountTag(id, version), now, now+int64(cfg.SessionTTL/time.Second))
	if err != nil {
		return "", 0, err
	}
	if err := tx.Commit(); err != nil {
		return "", 0, err
	}
	return id, cfg.SessionTTL, nil
}

func (s *Store) Valid(ctx context.Context, id string, version [32]byte) (bool, error) {
	if id == "" {
		return false, nil
	}
	key := sha256.Sum256([]byte(id))
	var tag []byte
	var created, expires int64
	err := s.db.QueryRowContext(ctx, "SELECT account_tag, created_at, expires_at FROM sessions WHERE id_hash=?", key[:]).Scan(&tag, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// 固定到期时间. 重启后系统时间回退到签发前时拒绝恢复.
	now := s.now().Unix()
	if now < created || now >= expires || !hmac.Equal(tag, accountTag(id, version)) {
		return false, s.Revoke(ctx, id)
	}
	return true, nil
}

func (s *Store) Revoke(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	key := sha256.Sum256([]byte(id))
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id_hash=?", key[:])
	return err
}
