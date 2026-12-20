package traffic

import (
	"context"
	"time"
)

// 先确认 nlbwmon 已保存本次采样, 再允许 SQLite 保存基准. 期间继续产生的流量仍计入重置后的增量.
func (s sample) checkpoint(ctx context.Context, src Source, mac string) bool {
	start := cycleStart(s.at)
	day := start.Format(time.DateOnly)
	if ctx.Err() != nil || src.CommitTraffic(ctx, day, mac, s.row) != nil {
		return false
	}
	// 跨周期或更改时区可能导致同一份计数落到其它日期的文件.
	now, err := src.LocalTime(ctx)
	current := cycleStart(now)
	return err == nil && ctx.Err() == nil && current.Equal(start) && current.Format(time.DateOnly) == day
}
