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

const (
	importRecoveryTimeout = 25 * time.Second
	allImportSteps        = 1<<importStepCount - 1
)

// 启动和导入期间持有配置独占锁, 按逆序处理整份记录.
func (a *api) recoverConfigImport(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, importRecoveryTimeout)
	defer cancel()
	return a.recoverImportSteps(ctx, allImportSteps)
}

func (a *api) recoverImportSteps(ctx context.Context, selected int) error {
	start := time.Now()
	row, err := a.db.PendingConfigImport(ctx)
	if err == nil {
		if row == nil || (selected != allImportSteps && row.Pending&selected == 0) {
			return nil
		}
		err = a.rollbackImport(ctx, row, selected)
	}
	if err != nil {
		diagnostics.Error(ctx, "system.rollback", "failed", diagnostics.Reason("rollback"), diagnostics.Elapsed(start))
		return errRollback
	}
	diagnostics.Info(ctx, "system.rollback", "success", diagnostics.Elapsed(start))
	return nil
}

func (a *api) rollbackImport(ctx context.Context, row *store.ConfigImport, selected int) error {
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
	// 时区重载会从 UCI 重设运行名称. 原先单独设置了运行名称时, 先完成待处理的时区恢复.
	separateName := names.Hostname != names.ConfiguredName()
	if separateName && pending&selected&(1<<importHostnameStep) != 0 {
		selected |= 1 << importTimezoneStep
	}
	for i, step := range slices.Backward(steps[:]) {
		if pending&selected&(1<<i) == 0 || !step.changed {
			continue
		}
		if i == importHostnameStep && separateName && pending&(1<<importTimezoneStep) != 0 {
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
	if pending&selected != 0 {
		return errRollback
	}
	if pending == 0 {
		return a.db.FinishConfigImport(ctx, nil)
	}
	return nil
}
