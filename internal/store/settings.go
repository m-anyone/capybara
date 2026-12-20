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

// 命令行单独修改会话时使用 0 保留当前端口.
const updateSettings = "UPDATE settings SET session_ttl_seconds=?, port=coalesce(nullif(?,0),port) WHERE id=1"

var errSessionTTL = errors.New("session-ttl must be whole seconds between 1m and 72h")

// 对导入的秒数直接校验, 避免换算为纳秒时溢出.
func validateSessionTTL(seconds int64) error {
	if seconds < 60 || seconds > 72*60*60 {
		return errSessionTTL
	}
	return nil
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
	if cfg.SessionTTL%time.Second != 0 {
		return errSessionTTL
	}
	seconds := int64(cfg.SessionTTL / time.Second)
	if err := validateSessionTTL(seconds); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, updateSettings, seconds, port)
	return err
}
