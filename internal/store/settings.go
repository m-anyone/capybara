package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Settings struct {
	SessionTTL  time.Duration
	MaxSessions int
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func settings(ctx context.Context, q queryer) (Settings, error) {
	var seconds, limit int
	err := q.QueryRowContext(ctx, "SELECT session_ttl_seconds, max_sessions FROM settings WHERE id=1").Scan(&seconds, &limit)
	if err != nil {
		return Settings{}, err
	}
	return Settings{time.Duration(seconds) * time.Second, limit}, nil
}

func (s *Store) Settings(ctx context.Context) (Settings, error) {
	return settings(ctx, s.db)
}

// 旧版备份和仅修改会话的命令用 0 表示保留已有端口.
const updateSettings = "UPDATE settings SET session_ttl_seconds=?, max_sessions=?, port=coalesce(nullif(?,0),port) WHERE id=1"

var errSessionTTL = errors.New("session-ttl must be whole seconds between 1m and 72h")

// 对导入的秒数直接校验, 避免换算为纳秒时溢出.
func validateSettings(seconds int64, limit int) error {
	if seconds < 60 || seconds > 72*60*60 {
		return errSessionTTL
	}
	if limit < 1 || limit > 1024 {
		return errors.New("max-sessions must be between 1 and 1024")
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
	if err := validateSettings(seconds, cfg.MaxSessions); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, updateSettings, seconds, cfg.MaxSessions, port)
	return err
}
