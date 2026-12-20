package server

import (
	"context"
	"errors"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/update"
)

type recoveryKind uint8

const (
	recoverReboot recoveryKind = iota
	recoverZone
	recoverImport
	recoverWiFi
	recoverLimits
	recoverArchive
	recoverUpdate
	recoveryCount
)

var recoveryNames = [recoveryCount]string{
	recoverImport: "import", recoverWiFi: "wifi", recoverZone: "timezone",
	recoverLimits: "limits", recoverReboot: "reboot", recoverArchive: "archive",
	recoverUpdate: "update",
}

func (id recoveryKind) mode() activityMode {
	if id == recoverImport || id == recoverReboot || id == recoverUpdate {
		return exclusiveChange
	}
	return sharedChange
}

func (a *api) scheduleImportRecovery() {
	if !a.importBlocked.Load() {
		a.scheduleRecovery(recoverImport)
	}
}

func (a *api) scheduleWiFiRecovery() {
	if a.runtime.RetryWiFi != nil {
		a.scheduleRecovery(recoverWiFi)
	}
}

func (a *api) checkWiFiRecovery() {
	if a.runtime.WiFiRecoveryStatus == nil || a.runtime.WiFiRecoveryStatus() == openwrt.WiFiRetry {
		a.scheduleWiFiRecovery()
	}
}

// 每次重试都重新读取所属系统的恢复记录, 由原有的校验与回滚操作决定如何收尾.
func (a *api) retryRecovery(ctx context.Context, id recoveryKind) bool {
	switch id {
	case recoverImport:
		return a.recoverConfigImport(quietImportRetry(ctx)) != nil && !a.importBlocked.Load()
	case recoverWiFi:
		return a.runtime.RetryWiFi != nil && a.runtime.RetryWiFi(ctx)
	case recoverZone:
		return a.recoverTimezone(ctx)
	case recoverLimits:
		return a.refreshDeviceLimits(ctx)
	case recoverReboot:
		pending := a.rebootPending.Load() && a.upgradeRebootGuard(ctx)
		a.syncImportReboot(ctx)
		return pending || a.rebootCleanup.Load()
	case recoverArchive:
		return a.retryArchive(ctx)
	case recoverUpdate:
		return a.cleanupUpdate(ctx, true)
	}
	return false
}

func (a *api) cleanupUpdate(ctx context.Context, retry bool) bool {
	if a.runtime.FinishUpdate == nil {
		return false
	}
	err := a.runtime.FinishUpdate()
	blocked := errors.Is(err, update.ErrCleanupConflict)
	wasBlocked := a.updateBlocked.Swap(blocked)
	switch {
	case blocked && !wasBlocked:
		diagnostics.Warn(ctx, "service.cleanup", "skipped", diagnostics.Reason("conflict"))
	case err != nil && (!retry || wasBlocked) && !blocked:
		diagnostics.Warn(ctx, "service.cleanup", "retry", diagnostics.Reason("storage"))
	case err == nil && retry:
		diagnostics.Info(ctx, "service.cleanup", "recovered")
	}
	return err != nil && !blocked
}
