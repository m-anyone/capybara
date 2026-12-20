package server

import (
	"context"
	"errors"
	"slices"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 运行时失败, 启动恢复和用户重试共用入口. 调用方在开放请求前或配置独占锁内执行.
func (a *api) recoverConfigImport(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	start := time.Now()
	row, err := a.db.PendingConfigImport(ctx)
	if err == nil {
		if row == nil {
			return nil
		}
		err = a.rollbackImport(ctx, row)
	}
	if err != nil {
		diagnostics.Error(ctx, "system.rollback", "failed", diagnostics.Reason("rollback"), diagnostics.Elapsed(start))
		return errRollback
	}
	diagnostics.Info(ctx, "system.rollback", "success", diagnostics.Elapsed(start))
	return nil
}

func (a *api) rollbackImport(ctx context.Context, row *store.ConfigImport) error {
	before, err := decodeImportSnapshot(row.Before)
	if err != nil {
		return err
	}
	target, err := decodeImportSnapshot(row.Target)
	if err != nil {
		return err
	}
	if target.Configured != nil {
		return errInvalidBackup
	}
	steps := a.importSteps(target, before, true)
	names := before.hostnameState()
	pending := row.Pending
	for i, step := range slices.Backward(steps[:]) {
		if pending&(1<<i) == 0 || !step.changed {
			continue
		}
		// 时区重载会从 UCI 重设运行名称. 等它恢复成功后, 再还原原先单独设置的运行名称.
		if i == importHostnameStep && pending&(1<<importTimezoneStep) != 0 && names.Hostname != names.ConfiguredName() {
			continue
		}
		err := step.replace(ctx)
		switch {
		case err == nil:
		case errors.Is(err, openwrt.ErrImportConflict), errors.Is(err, openwrt.ErrHostConflict):
			// 第三方已修改的配置由管理员接管. 日志仅包含配置类别和结果.
			diagnostics.Warn(ctx, step.action, "skipped", diagnostics.Reason("conflict"))
		default:
			diagnostics.Error(ctx, step.action, "failed", diagnostics.Reason("unavailable"))
			continue
		}
		// 独立清除已处理的步骤. 即使其它项仍需重试, 后续编辑也能保留.
		remaining := pending &^ (1 << i)
		if remaining == 0 || a.db.SetConfigImportPending(ctx, remaining) == nil {
			pending = remaining
		}
	}
	if pending != 0 {
		return errRollback
	}
	return a.db.FinishConfigImport(ctx, nil)
}
