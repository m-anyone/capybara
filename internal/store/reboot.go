package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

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

type RebootPlan struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
	Days    []int  `json:"days"`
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

func (s *Store) RebootPlan(ctx context.Context) (RebootPlan, error) {
	return rebootPlan(ctx, s.db)
}

func rebootPlan(ctx context.Context, q queryer) (RebootPlan, error) {
	var p RebootPlan
	var mask int
	err := q.QueryRowContext(ctx, "SELECT enabled, at_time, days FROM reboot_plan WHERE id=1").
		Scan(&p.Enabled, &p.Time, &mask)
	if err != nil {
		return RebootPlan{}, err
	}
	for day := 1; day <= 7; day++ {
		if mask&(1<<(day-1)) != 0 {
			p.Days = append(p.Days, day)
		}
	}
	return p, nil
}

const updateRebootPlan = "UPDATE reboot_plan SET enabled=?1, at_time=?2, days=?3, saved_at=?4 WHERE id=1"

func (s *Store) SetRebootPlan(ctx context.Context, p RebootPlan) error {
	if !p.Valid() {
		return errors.New("invalid reboot plan")
	}
	_, err := s.db.ExecContext(ctx, updateRebootPlan, p.Enabled, p.Time, p.dayMask(), s.now().Unix())
	return err
}

// ClaimReboot 按路由器的当地时间匹配. 保存后从下一分钟生效, 用当地分钟去重以覆盖夏令时回拨.
func (s *Store) ClaimReboot(ctx context.Context, local time.Time) (bool, error) {
	const due = ` WHERE id=1 AND enabled=1 AND at_time=? AND (days & ?)<>0 AND saved_at<? AND last_local_minute<?`
	dayBit := 1 << ((int(local.Weekday()) + 6) % 7)
	minuteStart := local.Unix() - int64(local.Second())
	slot := local.Format("2006-01-02 15:04")
	args := []any{local.Format("15:04"), dayBit, minuteStart, slot}

	// 通常只读. 到点后用相同条件原子更新, 多个进程中只有写入成功的进程可触发重启.
	var matched int
	err := s.db.QueryRowContext(ctx, "SELECT 1 FROM reboot_plan"+due, args...).Scan(&matched)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	result, err := s.db.ExecContext(ctx, "UPDATE reboot_plan SET last_local_minute=?"+due, append([]any{slot}, args...)...)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}
