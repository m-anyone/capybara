package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Config 仅包含可迁移的应用设置. 会话凭据、开关机历史和计划执行记录归属原设备.
type Config struct {
	SessionTTLSeconds int64        `json:"sessionTTLSeconds"`
	MaxSessions       int          `json:"maxSessions"`
	RebootPlan        RebootPlan   `json:"rebootPlan"`
	DeviceNotes       []DeviceNote `json:"deviceNotes"`
}

type DeviceNote struct {
	MAC  string `json:"mac"`
	Note string `json:"note"`
}

func (cfg Config) Valid() bool {
	if validateSettings(cfg.SessionTTLSeconds, cfg.MaxSessions) != nil || !cfg.RebootPlan.Valid() || cfg.DeviceNotes == nil {
		return false
	}
	seen := make(map[string]bool, len(cfg.DeviceNotes))
	for _, row := range cfg.DeviceNotes {
		if seen[row.MAC] || row.MAC != strings.ToLower(row.MAC) || !validConfigText(row.MAC, 17, 17) ||
			!validConfigText(row.Note, 1, 64) {
			return false
		}
		seen[row.MAC] = true
	}
	return true
}

// 与 SQLite 的 length(TEXT) 一致, 按字符计数并排除会截断长度的 NUL.
func validConfigText(text string, min, max int) bool {
	size := utf8.RuneCountInString(text)
	return size >= min && size <= max && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// 从同一个 SQLite 快照读取全部设置, 包括当前离线设备的备注.
func (s *Store) ExportConfig(ctx context.Context) (Config, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Config{}, err
	}
	defer tx.Rollback()
	opts, err := settings(ctx, tx)
	if err != nil {
		return Config{}, err
	}
	plan, err := rebootPlan(ctx, tx)
	if err != nil {
		return Config{}, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT mac,note FROM device_notes ORDER BY mac")
	if err != nil {
		return Config{}, err
	}
	defer rows.Close()
	notes := []DeviceNote{}
	for rows.Next() {
		var row DeviceNote
		if err := rows.Scan(&row.MAC, &row.Note); err != nil {
			return Config{}, err
		}
		notes = append(notes, row)
	}
	if err := rows.Err(); err != nil {
		return Config{}, err
	}
	if err := tx.Commit(); err != nil {
		return Config{}, err
	}
	return Config{
		SessionTTLSeconds: int64(opts.SessionTTL / time.Second),
		MaxSessions:       opts.MaxSessions,
		RebootPlan:        plan,
		DeviceNotes:       notes,
	}, nil
}

func (s *Store) ImportConfig(ctx context.Context, cfg Config) error {
	if !cfg.Valid() {
		return errors.New("invalid application config")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, updateSettings, cfg.SessionTTLSeconds, cfg.MaxSessions); err != nil {
		return err
	}
	// 仅在计划内容变化时更新保存时间, 让新计划从下一分钟生效并保留目标机的执行去重记录.
	const changed = updateRebootPlan + " AND (enabled<>?1 OR at_time<>?2 OR days<>?3)"
	p := cfg.RebootPlan
	if _, err := tx.ExecContext(ctx, changed, p.Enabled, p.Time, p.dayMask(), s.now().Unix()); err != nil {
		return err
	}
	// 以文件中的备注列表为准, 整个替换与其余设置一起提交或回滚.
	if _, err := tx.ExecContext(ctx, "DELETE FROM device_notes"); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO device_notes(mac,note) VALUES(?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, row := range cfg.DeviceNotes {
		if _, err := stmt.ExecContext(ctx, row.MAC, row.Note); err != nil {
			return err
		}
	}
	return tx.Commit()
}
