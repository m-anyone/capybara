package server

import (
	"context"
	"errors"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 先升级能够精确识别的受管命令. 管理员自行编辑的计划保留原内容, 临时故障继续重试.
func (a *api) upgradeRebootGuard(ctx context.Context) bool {
	if a.runtime.UpgradeRebootGuard == nil {
		return false
	}
	err := a.runtime.UpgradeRebootGuard(ctx)
	conflict := errors.Is(err, openwrt.ErrCronConflict)
	retry := err != nil && !conflict
	previous := a.rebootPending.Swap(retry)
	switch {
	case conflict:
		diagnostics.Warn(ctx, "reboot.guard", "skipped", diagnostics.Reason("conflict"))
	case retry && !previous:
		diagnostics.Warn(ctx, "reboot.guard", "retry", diagnostics.Reason("config"))
	case previous && !retry:
		diagnostics.Info(ctx, "reboot.guard", "recovered")
	}
	return retry
}

func (a *api) pauseImportReboot() error {
	if a.runtime.PauseReboot == nil {
		return nil
	}
	return a.runtime.PauseReboot(true)
}

// 导入持有独占锁, 手动分步恢复持有 importGate. 仅当时区和重启计划均已确定才放行定时重启.
func (a *api) syncImportReboot(ctx context.Context) {
	if a.runtime.PauseReboot == nil {
		return
	}
	mask, _, err := a.db.ConfigImportStatus(ctx)
	if errors.Is(err, store.ErrConfigImportCorrupt) && a.importBlocked.Load() {
		// 进度损坏时保留已有的暂停标记, 待用户重新核对导入时同步处理.
		a.rebootCleanup.Store(false)
		return
	}
	if err == nil {
		err = a.runtime.PauseReboot(mask&(1<<importPlanStep|1<<importTimezoneStep) != 0)
	}
	if err != nil {
		if !a.rebootCleanup.Swap(true) {
			diagnostics.Warn(ctx, "system.reboot_pause", "retry", diagnostics.Reason("storage"))
		}
	} else if a.rebootCleanup.Swap(false) {
		diagnostics.Info(ctx, "system.reboot_pause", "recovered")
	}
}

func (a *api) reconcileImportReboot() {
	if a.runtime.PauseReboot == nil {
		return
	}
	ctx, cancel := context.WithTimeout(a.logs.Context(context.Background()), 3*time.Second)
	defer cancel()
	a.syncImportReboot(ctx)
	if a.rebootCleanup.Load() {
		a.scheduleRecovery(recoverReboot)
	}
}
