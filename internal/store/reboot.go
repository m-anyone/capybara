package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// 数据库 v2 引入服务内调度. v5 仅暂存迁移到 OpenWrt cron 所需的设置.
const rebootSchema = `
CREATE TABLE reboot_plan (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
  at_time TEXT NOT NULL CHECK (at_time GLOB '[0-2][0-9]:[0-5][0-9]' AND at_time < '24:00'),
  days INTEGER NOT NULL CHECK (days BETWEEN 1 AND 127),
  saved_at INTEGER NOT NULL,
  last_local_minute TEXT NOT NULL
) STRICT;
INSERT INTO reboot_plan VALUES (1, 0, '04:00', 127, 0, '');
PRAGMA user_version = 2;
`

const migrateCronSchema = `
CREATE TABLE pending_cron AS
  SELECT enabled, at_time, days FROM reboot_plan
  WHERE enabled=1 OR at_time<>'04:00' OR days<>127;
DROP TABLE reboot_plan;
PRAGMA user_version = 5;
`

type RebootPlan struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
	Days    []int  `json:"days"`
}

func DefaultRebootPlan() RebootPlan {
	return RebootPlan{Time: "04:00", Days: []int{1, 2, 3, 4, 5, 6, 7}}
}

// 周一到周日分别对应最低的 7 位. 返回 0 表示日期列表为空或无效.
func (p RebootPlan) dayMask() int {
	mask := 0
	for _, day := range p.Days {
		if day < 1 || day > 7 {
			return 0
		}
		bit := 1 << (day - 1)
		if mask&bit != 0 {
			return 0
		}
		mask |= bit
	}
	return mask
}

func (p RebootPlan) Valid() bool {
	_, err := time.Parse("15:04", p.Time)
	return err == nil && len(p.Time) == 5 && p.dayMask() != 0
}

// cron 会将星期排序, 同一组生效日期可以来自不同顺序的备份.
func (p RebootPlan) Equal(other RebootPlan) bool {
	return p.Enabled == other.Enabled && p.Time == other.Time && p.dayMask() == other.dayMask()
}

// LegacyRebootPlan 只读取旧版待迁移记录. cron 写入失败时保留原值供下次启动重试.
func (s *Store) LegacyRebootPlan(ctx context.Context) (*RebootPlan, error) {
	var p RebootPlan
	var mask int
	err := s.db.QueryRowContext(ctx, "SELECT enabled, at_time, days FROM pending_cron").
		Scan(&p.Enabled, &p.Time, &mask)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for day := 1; day <= 7; day++ {
		if mask&(1<<(day-1)) != 0 {
			p.Days = append(p.Days, day)
		}
	}
	if !p.Valid() || mask != p.dayMask() {
		return nil, errors.New("invalid legacy reboot plan")
	}
	return &p, nil
}

const clearLegacyRebootPlan = "DELETE FROM pending_cron"

// ClearLegacyRebootPlan 在 cron 接管或用户成功保存新计划后调用.
func (s *Store) ClearLegacyRebootPlan(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, clearLegacyRebootPlan)
	return err
}
