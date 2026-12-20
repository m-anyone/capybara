package server

import (
	"context"
	"errors"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 启动时先恢复中断的配置变更, 再核对相关系统服务.
func (a *api) AdoptSystemConfig(ctx context.Context) {
	ctx = a.logs.Context(ctx)
	// 时区恢复和导入回滚可能触发重试. 启动检查完成后再允许后台写入.
	a.migration.Lock()
	defer a.migration.Unlock()
	zone, stopZone := context.WithTimeout(ctx, 35*time.Second)
	if a.recoverTimezone(zone) {
		a.scheduleRetry(&a.zoneRetries, a.recoverTimezone)
	}
	stopZone()
	_ = a.recoverConfigImport(ctx)
	// 限速和流量归档独立核对, 各自处理启动失败.
	check, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if a.refreshDeviceLimits(check) {
		a.scheduleRetry(&a.limitRetries, a.refreshDeviceLimits)
	}
	_ = a.scheduleTraffic(ctx)
	// 开机时仍在等待无线接口就绪的编辑, 交给后台继续核对.
	a.scheduleWiFiEdits()
}

// 读取和导出使用同一份系统计划. 执行服务异常时仍可查看, 恢复或关闭已有计划.
func (a *api) readRebootPlan(ctx context.Context) (store.RebootPlan, string, error) {
	plan, err := a.router.RebootPlan(ctx)
	switch {
	case errors.Is(err, openwrt.ErrCronMissing):
		return plan, "missing", nil
	case errors.Is(err, openwrt.ErrCronStopped):
		return plan, "stopped", nil
	case err != nil:
		return store.RebootPlan{}, "", err
	}
	return plan, "", nil
}
