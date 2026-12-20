package server

import (
	"context"
	"errors"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

// 手动修改和配置导入共用恢复入口. 导入步骤仍由原有的导入记录独立跟踪.
func (a *api) timezoneResult(ctx context.Context, err error) error {
	if errors.Is(err, openwrt.ErrTimezonePending) {
		a.noteTimezonePending(ctx)
		a.scheduleRetry(&a.zoneRetries, a.recoverTimezone)
	} else if errors.Is(err, openwrt.ErrTimezoneConflict) {
		diagnostics.Warn(ctx, "system.timezone_recovery", "skipped", diagnostics.Reason("timezone_conflict"))
	}
	return err
}

func (a *api) noteTimezonePending(ctx context.Context) {
	if a.zonePending.Add(1) == 1 {
		diagnostics.Warn(ctx, "system.timezone_recovery", "retry")
	}
}

func (a *api) recoverTimezone(ctx context.Context) bool {
	pending := a.zonePending.Load()
	err := a.router.RecoverTimezone(ctx)
	switch {
	case errors.Is(err, openwrt.ErrTimezoneConflict):
		diagnostics.Warn(ctx, "system.timezone_recovery", "skipped", diagnostics.Reason("timezone_conflict"))
	case err != nil:
		if ctx.Err() != context.Canceled {
			a.noteTimezonePending(ctx)
		}
		return true
	}
	// 恢复期间收到的新请求仍需要核对. 实际恢复成功由 OpenWrt 客户端记录.
	a.zonePending.CompareAndSwap(pending, 0)
	return false
}
