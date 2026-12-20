package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Settings struct {
	SessionTTL time.Duration
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func settings(ctx context.Context, q queryer) (Settings, error) {
	var seconds int64
	err := q.QueryRowContext(ctx, "SELECT session_ttl_seconds FROM settings WHERE id=1").Scan(&seconds)
	if err != nil {
		return Settings{}, err
	}
	return Settings{SessionTTL: time.Duration(seconds) * time.Second}, nil
}

func (s *Store) Settings(ctx context.Context) (Settings, error) {
	return settings(ctx, s.db)
}

func (s *Store) SetSettings(ctx context.Context, cfg Settings) error {
	return s.setSettings(ctx, cfg, 0)
}

// 命令行同时指定会话设置和端口时, 用一条语句原子更新.
func (s *Store) SetSettingsAndPort(ctx context.Context, cfg Settings, port int) error {
	if !ValidPort(port) {
		return errPort
	}
	return s.setSettings(ctx, cfg, port)
}

func (s *Store) setSettings(ctx context.Context, cfg Settings, port int) error {
	ttl := cfg.SessionTTL
	if ttl < time.Minute || ttl > 72*time.Hour || ttl%time.Second != 0 {
		return errors.New("session-ttl must be whole seconds between 1m and 72h")
	}
	// 命令行单独修改会话时使用 0 保留当前端口.
	const update = "UPDATE settings SET session_ttl_seconds=?, port=coalesce(nullif(?,0),port) WHERE id=1"
	_, err := s.db.ExecContext(ctx, update, int64(ttl/time.Second), port)
	return err
}
