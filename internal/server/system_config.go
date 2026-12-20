package server

import (
	"context"
	"errors"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 旧版数据库只参与一次交接. 已写入的 cron 条目优先, 避免恢复旧库时覆盖系统计划.
func (a *api) AdoptSystemConfig(ctx context.Context) {
	ctx = a.logs.Context(ctx)
	// 启动期间的时区恢复和导入回滚可能触发重试. 完成交接后再允许后台写入.
	a.migration.Lock()
	defer a.migration.Unlock()
	zone, stopZone := context.WithTimeout(ctx, 35*time.Second)
	if a.recoverTimezone(zone) {
		a.scheduleRetry(&a.zoneRetries, a.recoverTimezone)
	}
	stopZone()
	// 先恢复真实的 cron 配置, 再交接旧版计划. 其它服务可以独立启动.
	if a.recoverConfigImport(ctx) == nil {
		if err := a.adoptRebootPlan(ctx); err != nil {
			diagnostics.Error(ctx, "reboot.migrate", "failed", diagnostics.Reason("unavailable"))
		}
	}
	// 现有限速规则沿用 UCI, 为旧部署补齐系统钩子. 两项迁移相互独立.
	check, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if a.refreshDeviceLimits(check) {
		a.scheduleRetry(&a.limitRetries, a.refreshDeviceLimits)
	}
	// 已按日统计的旧部署在升级后补齐 cron. 调度失败时保持 Web 和实时采样可用.
	_ = a.scheduleTraffic(ctx)
	// 开机时仍在等待无线接口就绪的编辑, 交给后台继续核对.
	a.scheduleWiFiEdits()
}

func (a *api) adoptRebootPlan(ctx context.Context) error {
	old, err := a.db.LegacyRebootPlan(ctx)
	if err != nil {
		return err
	}
	if old == nil {
		// 已升级过 SQLite 的设备也可能仍在直接执行旧版 cron 重启命令.
		return a.router.MigrateRebootPlan(ctx, store.DefaultRebootPlan())
	}
	if err := a.router.MigrateRebootPlan(ctx, *old); err != nil {
		a.pendingPlan.Store(old)
		return err
	}
	a.pendingPlan.Store(nil)
	if err := a.db.ClearLegacyRebootPlan(ctx); err != nil {
		return err
	}
	diagnostics.Info(ctx, "reboot.migrate", "success")
	return nil
}

// 读取和导出使用同一份系统计划. 执行服务异常时仍可查看、恢复或关闭已有计划.
func (a *api) readRebootPlan(ctx context.Context) (store.RebootPlan, string, error) {
	plan, issue, err := a.systemRebootPlan(ctx)
	// 系统里已另存的停用计划也有自己的时间和星期, 作为下一次编辑的原值.
	if old := a.pendingPlan.Load(); old != nil && err == nil && issue == "" && plan.Equal(store.DefaultRebootPlan()) {
		return *old, "pending", nil
	}
	return plan, issue, err
}

func (a *api) systemRebootPlan(ctx context.Context) (store.RebootPlan, string, error) {
	plan, err := a.router.RebootPlan(ctx)
	switch {
	case errors.Is(err, openwrt.ErrCronPending):
		return plan, "pending", nil
	case errors.Is(err, openwrt.ErrCronMissing):
		return plan, "missing", nil
	case errors.Is(err, openwrt.ErrCronStopped):
		return plan, "stopped", nil
	case err != nil:
		return store.RebootPlan{}, "", err
	}
	return plan, "", nil
}
