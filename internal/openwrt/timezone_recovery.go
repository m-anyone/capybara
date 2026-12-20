package openwrt

import (
	"context"
	"errors"
	"time"

	"capybara/internal/diagnostics"
)

var (
	ErrTimezonePending  = errors.New("openwrt: timezone or cron recovery pending")
	ErrTimezoneConflict = errors.New("openwrt: timezone changed during recovery")
)

// 修改前保存原时区和 cron 状态.
func (m cronManager) applyTimezone(ctx context.Context, change *timezoneChange) error {
	state, err := m.timezoneState(ctx)
	if err != nil {
		return err
	}
	if change == nil && !state.running {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	record := timezoneRecord{Change: change, Running: state.running, Enabled: state.enabled}
	c := m.client
	if err := c.saveTimezoneRecord(record); err != nil {
		return errUnavailable
	}

	// 浏览器断开后仍完成应用或恢复, 外部命令各有独立超时.
	ctx = context.WithoutCancel(ctx)
	if change != nil {
		err = c.applyZone(ctx, change.Before, change.After)
	}
	restarted := err == nil && state.running
	if restarted {
		err = m.startTimezoneCron(ctx, "restart", state.enabled)
	}
	if err == nil {
		return c.finishTimezone()
	}
	if recovery := m.restoreTimezone(ctx, record, restarted); recovery != nil {
		return recovery
	}
	return err
}

func (c *Client) RecoverTimezone(ctx context.Context) error {
	unlock, err := lockTimezone(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return (cronManager{c, c.timezoneCronPath}).resumeTimezone(ctx)
}

func (m cronManager) resumeTimezone(ctx context.Context) error {
	record, err := m.client.timezoneRecord()
	if err != nil {
		return ErrTimezonePending
	}
	if record == nil {
		return nil
	}
	return m.restoreTimezone(ctx, *record, true)
}

// 处理进程退出、命令超时和服务启动失败. 恢复后才清除记录, 便于下一次重试继续.
func (m cronManager) restoreTimezone(ctx context.Context, record timezoneRecord, reload bool) error {
	c := m.client
	start := time.Now()
	zoneErr := c.restoreZone(ctx, record.Change)
	conflict := errors.Is(zoneErr, ErrTimezoneConflict)
	// 即使时区还在等待恢复, 也优先拉起此次操作意外停止的 cron, 保护其它定时任务.
	cronErr := m.restoreTimezoneCron(ctx, record, reload && zoneErr == nil)
	if cronErr != nil || zoneErr != nil && !conflict {
		return ErrTimezonePending
	}
	if err := c.finishTimezone(); err != nil {
		return err
	}
	if conflict {
		return zoneErr
	}
	diagnostics.Info(ctx, "system.timezone_recovery", "recovered", diagnostics.Elapsed(start))
	return nil
}

func (c *Client) restoreZone(ctx context.Context, change *timezoneChange) error {
	if change == nil {
		return nil
	}
	state, err := c.readZones(ctx)
	if err != nil {
		return err
	}
	// 其它管理工具可能已提交新的时区或 POSIX 规则. 恢复只在本次操作的两端之间进行.
	if state.zoneSetting != change.Before && state.zoneSetting != change.After {
		return ErrTimezoneConflict
	}
	if state.zoneSetting == change.Before && state.Active {
		return nil
	}
	if state.Pending {
		return errUnavailable
	}
	return c.applyZone(ctx, state.zoneSetting, change.Before)
}
