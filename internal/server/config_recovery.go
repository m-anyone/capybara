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

type importRetryKey struct{}

// 首次失败已记录详细原因. 自动重试只记录需要人工核对的冲突和最终恢复.
func quietImportRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, importRetryKey{}, true)
}

// 启动和导入期间持有配置独占锁, 按逆序处理整份记录.
func (a *api) recoverConfigImport(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, importRecoveryTimeout)
	defer cancel()
	return a.recoverImportSteps(ctx, allImportSteps)
}

func (a *api) recoverImportSteps(ctx context.Context, selected int) error {
	defer a.reconcileImportReboot()
	start := time.Now()
	quiet, _ := ctx.Value(importRetryKey{}).(bool)
	row, err := a.db.PendingConfigImport(ctx)
	if err == nil {
		if row == nil || (selected != allImportSteps && row.Pending&selected == 0) {
			if row == nil {
				a.importBlocked.Store(false)
			}
			return nil
		}
		err = a.rollbackImport(ctx, row, selected, quiet)
	}
	// 损坏的进度或快照需要人工核对, 继续定时读取同一份快照只会重复消耗资源.
	blocked := errors.Is(err, store.ErrConfigImportCorrupt) || errors.Is(err, errInvalidBackup)
	wasBlocked := a.importBlocked.Swap(blocked)
	if err != nil {
		if blocked && !wasBlocked {
			diagnostics.Error(ctx, "system.rollback", "failed", diagnostics.Reason("import_corrupt"))
		} else if !quiet && !blocked {
			diagnostics.Error(ctx, "system.rollback", "failed", diagnostics.Reason("rollback"), diagnostics.Elapsed(start))
		}
		return errRollback
	}
	// 设置页只需恢复正在编辑的字段. 整份记录完成清理后才报告回滚成功.
	if row.Pending == 0 {
		diagnostics.Info(ctx, "system.rollback", "success", diagnostics.Elapsed(start))
	}
	return nil
}

func (a *api) rollbackImport(ctx context.Context, row *store.ConfigImport, selected int, quiet bool) error {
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
	// 时区重载会从 UCI 重设运行名称. 原先单独设置了运行名称时, 先完成待处理的时区恢复.
	separateName := names.Hostname != names.ConfiguredName()
	if separateName && row.Pending&selected&(1<<importHostnameStep) != 0 {
		selected |= 1 << importTimezoneStep
	}
	for i, step := range slices.Backward(steps[:]) {
		if row.Pending&selected&(1<<i) == 0 || !step.changed {
			continue
		}
		// 旧重启命令仍在等待升级时保留进度, 升级后再按原值核对.
		if i == importPlanStep && a.rebootPending.Load() {
			continue
		}
		// 后台按时区事务、导入记录的顺序收尾, 避免两个任务互相重新唤醒.
		if i == importTimezoneStep && quiet && a.zonePending.Load() != 0 {
			continue
		}
		if i == importHostnameStep && separateName && row.Pending&(1<<importTimezoneStep) != 0 {
			continue
		}
		err := step.replace(ctx)
		switch {
		case err == nil:
		case errors.Is(err, openwrt.ErrImportConflict), errors.Is(err, openwrt.ErrHostConflict):
			// 第三方已修改的配置由管理员接管. 日志仅包含配置类别和结果.
			diagnostics.Warn(ctx, step.action, "skipped", diagnostics.Reason("conflict"))
		default:
			if !quiet {
				diagnostics.Error(ctx, step.action, "failed", diagnostics.Reason("unavailable"))
			}
			continue
		}
		// 独立清除已处理的步骤. 即使其它项仍需重试, 后续编辑也能保留.
		remaining := row.Pending &^ (1 << i)
		if remaining == 0 || a.db.SetConfigImportPending(ctx, remaining) == nil {
			row.Pending = remaining
		}
	}
	if row.Pending&selected != 0 {
		return errRollback
	}
	if row.Pending == 0 {
		return a.db.FinishConfigImport(ctx, nil)
	}
	return nil
}
