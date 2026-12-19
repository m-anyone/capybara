package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Config 沿用已有备份格式. RebootPlan 由配置迁移接口与 OpenWrt cron 同步.
type Config struct {
	SessionTTLSeconds int64        `json:"sessionTTLSeconds"`
	MaxSessions       int          `json:"maxSessions"`
	Port              int          `json:"port,omitempty"`
	RebootPlan        RebootPlan   `json:"rebootPlan"`
	DeviceNotes       []DeviceNote `json:"deviceNotes"`
}

type DeviceNote struct {
	MAC  string `json:"mac"`
	Note string `json:"note"`
}

func (cfg Config) Valid() bool {
	if cfg.Port != 0 && !ValidPort(cfg.Port) {
		return false
	}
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

// 从同一个 SQLite 快照读取应用设置和备注. 重启计划由导出接口填入系统值.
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
	port, err := readPort(ctx, tx)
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
		Port:              port,
		RebootPlan:        DefaultRebootPlan(),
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
	// 在同一写事务中检查恢复记录, 保护跨进程导入中的应用配置.
	var pending bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM config_import)
		OR EXISTS(SELECT 1 FROM config_import_step)`).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return errors.New("configuration import pending")
	}
	if err := writeConfig(ctx, tx, cfg); err != nil {
		return err
	}
	return tx.Commit()
}

func writeConfig(ctx context.Context, tx *sql.Tx, cfg Config) error {
	if _, err := tx.ExecContext(ctx, updateSettings, cfg.SessionTTLSeconds, cfg.MaxSessions, cfg.Port); err != nil {
		return err
	}
	// 导入接口先应用系统配置. 清理旧计划与导入应用设置共用事务, 失败时一起回滚.
	if _, err := tx.ExecContext(ctx, clearLegacyRebootPlan); err != nil {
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
	return nil
}
