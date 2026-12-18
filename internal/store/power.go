package store

import (
	"context"
	"time"
)

// 当前启动信息由内核提供. 关机时才保留即将丢失的周期, 按写入顺序保留最近九条.
const powerSchema = `
CREATE TABLE power_cycles (
  id INTEGER PRIMARY KEY,
  boot_id TEXT NOT NULL UNIQUE CHECK (length(boot_id) > 0),
  started TEXT NOT NULL CHECK (length(started) > 0),
  stopped TEXT NOT NULL CHECK (length(stopped) > 0)
) STRICT;
CREATE TRIGGER limit_power_cycles AFTER INSERT ON power_cycles
BEGIN
  DELETE FROM power_cycles WHERE id NOT IN (SELECT id FROM power_cycles ORDER BY id DESC LIMIT 9);
END;
PRAGMA user_version = 3;
`

type PowerCycle struct {
	Started time.Time  `json:"started"`
	Stopped *time.Time `json:"stopped"`
	Current bool       `json:"current"`
}

// 同一启动周期的关机钩子可重复调用, 以首次写入的时间为准.
func (s *Store) RecordShutdown(ctx context.Context, bootID string, started, stopped time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO power_cycles(boot_id,started,stopped) VALUES(?,?,?)
		ON CONFLICT(boot_id) DO NOTHING`, bootID, started.Format(time.RFC3339Nano), stopped.Format(time.RFC3339Nano))
	return err
}

func (s *Store) PowerHistory(ctx context.Context, currentBootID string) ([]PowerCycle, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT started, stopped FROM power_cycles WHERE boot_id<>? ORDER BY id DESC LIMIT 9", currentBootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	history := []PowerCycle{}
	for rows.Next() {
		var started, stopped string
		if err := rows.Scan(&started, &stopped); err != nil {
			return nil, err
		}
		start, err := time.Parse(time.RFC3339Nano, started)
		if err != nil {
			return nil, err
		}
		end, err := time.Parse(time.RFC3339Nano, stopped)
		if err != nil {
			return nil, err
		}
		history = append(history, PowerCycle{Started: start, Stopped: &end})
	}
	return history, rows.Err()
}
