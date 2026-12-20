package traffic

import (
	"context"
	"errors"
	"time"

	"capybara/internal/openwrt"
)

// 普通查询只采样. 主动重置和恢复已受理的重置共用同一套落盘与配置校验.
func (h *History) sample(ctx context.Context, src Source, mac string, checkpoint bool) (sample, error) {
	s, err := live(ctx, src, mac)
	if err == nil && checkpoint {
		err = s.checkpoint(ctx, src, mac)
	}
	h.discardMismatchedCache(err)
	return s, err
}

// 先确认 nlbwmon 已保存本次采样, 再允许 SQLite 保存基准. 期间继续产生的流量仍计入重置后的增量.
func (s sample) checkpoint(ctx context.Context, src Source, mac string) error {
	start := cycleStart(s.at)
	day := start.Format(time.DateOnly)
	if ctx.Err() != nil {
		return ErrResetCheckpoint
	}
	if err := src.CommitTraffic(ctx, day, mac, s.row); err != nil {
		// 采样后服务发生切换时, 先修复运行配置再重新确认重置.
		if errors.Is(err, openwrt.ErrNLBWMismatch) {
			return err
		}
		return ErrResetCheckpoint
	}
	// 跨周期或更改时区可能导致同一份计数落到其它日期的文件.
	now, err := src.LocalTime(ctx)
	current := cycleStart(now)
	if err != nil || ctx.Err() != nil || !current.Equal(start) || current.Format(time.DateOnly) != day {
		return ErrResetCheckpoint
	}
	return nil
}
