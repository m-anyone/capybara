package server

import (
	"context"
	"errors"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/store"
)

var (
	errCleanupCancelled = errors.New("device reconnected or blocked")
	errDeviceChanged    = errors.New("device changed")
	errDeviceConfig     = errors.New("device configuration unavailable")
	errCleanupPending   = errors.New("device cleanup pending")
)

func configured(c store.DeviceCleanup) bool {
	return c.Hostname != "" || c.IP != "" || c.Upload != 0 || c.Download != 0 || c.ProxyRevision != ""
}

// 仅自动清理有真实在线记录的设备. 受保护名单, 最新快照和过期条件在同一把锁内核对.
// 需要修改 OpenWrt 的任务先入库, 再交给共用恢复调度器按 MAC 分别处理.
func (a *api) expireDevices(ctx context.Context) bool {
	finish := a.beginActivity(nil, sharedChange)
	if finish == nil {
		a.sampleDevices(ctx)
		return false
	}
	defer finish()
	h := &a.history
	h.edits.Lock()
	defer h.edits.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	views, _, err := a.deviceViews(ctx, true)
	if err != nil {
		return false
	}
	before := time.Now().Add(-deviceRetention).Unix()
	for _, v := range views {
		d := v.row
		if d.Online || d.Blocked || d.ConfigError || d.LastSeen == 0 || d.LastSeen >= before {
			continue
		}
		if !configured(v.plan) {
			if _, err := a.db.DeleteDeviceRecord(ctx, d.MAC, d.LastSeen, d.Alias); err != nil {
				return false
			}
			continue
		}
		created, err := a.db.BeginDeviceCleanup(ctx, v.plan)
		if err != nil {
			return false
		}
		if created {
			a.scheduleRecovery(recoverDeviceCleanup)
		}
	}
	return true
}

func (a *api) confirmDeviceCleanup(ctx context.Context, mac, revision string) error {
	h := &a.history
	h.edits.Lock()
	defer h.edits.Unlock()
	job, err := a.prepareDeviceCleanup(ctx, mac, revision)
	if err != nil || job == nil {
		return err
	}
	if err := a.runDeviceCleanup(ctx, *job); err != nil {
		a.scheduleRecovery(recoverDeviceCleanup)
		if isCleanupConflict(err) || errors.Is(err, errCleanupCancelled) {
			return errDeviceChanged
		}
		return errCleanupPending
	}
	return nil
}

// 连接历史和别名在同一事务内删除. 涉及系统配置时, 在第一个写入前登记待清理的原值.
func (a *api) prepareDeviceCleanup(ctx context.Context, mac, revision string) (*store.DeviceCleanup, error) {
	a.history.mu.Lock()
	defer a.history.mu.Unlock()
	views, _, err := a.deviceViews(ctx, true)
	if err != nil {
		return nil, err
	}
	v, found := views[mac]
	if !found || v.row.Online || v.row.Blocked || v.forgetRevision() != revision {
		return nil, errDeviceChanged
	}
	if v.row.ConfigError {
		return nil, errDeviceConfig
	}
	jobs, err := a.db.DeviceCleanups(ctx)
	if err != nil {
		return nil, err
	}
	for _, old := range jobs {
		if old.MAC != mac {
			continue
		}
		// 继续确认已提交的步骤. 现场存在其它改动时, 用本次确认的范围替换旧任务.
		if old == v.plan || cleanupStep(old) == v.plan {
			if a.cleanupBlocked.Load() {
				a.scheduleRecovery(recoverDeviceCleanup)
			}
			return &old, nil
		}
		if err := cleanupResult(a.db.FinishDeviceCleanup(ctx, old, false)); err != nil {
			return nil, err
		}
		a.scheduleRecovery(recoverDeviceCleanup)
	}
	if !configured(v.plan) {
		return nil, cleanupResult(a.db.DeleteDeviceRecord(ctx, mac, v.plan.LastSeen, v.row.Alias))
	}
	return &v.plan, cleanupResult(a.db.BeginDeviceCleanup(ctx, v.plan))
}

func cleanupResult(ok bool, err error) error {
	if err == nil && !ok {
		return errDeviceChanged
	}
	return err
}

func isCleanupConflict(err error) bool {
	return errors.Is(err, proxy.ErrChanged) || errors.Is(err, proxy.ErrConflict) || errors.Is(err, errDeviceChanged) ||
		errors.Is(err, openwrt.ErrDeviceHostnameBlocked) || errors.Is(err, openwrt.ErrDeviceIPBlocked) ||
		errors.Is(err, openwrt.ErrDeviceHostnameUnsupported) || errors.Is(err, openwrt.ErrDeviceIPUnsupported) ||
		errors.Is(err, openwrt.ErrHostsPending) || errors.Is(err, openwrt.ErrHostnameChanged) ||
		errors.Is(err, openwrt.ErrDeviceIPChanged) || errors.Is(err, openwrt.ErrLimitChanged)
}

func (a *api) recoverDeviceCleanups(ctx context.Context) bool {
	h := &a.history
	h.edits.Lock()
	defer h.edits.Unlock()
	jobs, err := a.db.DeviceCleanups(ctx)
	if err != nil {
		return true
	}
	var blocked, retry bool
	for _, job := range jobs {
		if ctx.Err() != nil {
			return true
		}
		err := a.runDeviceCleanup(ctx, job)
		if errors.Is(err, errCleanupCancelled) {
			continue
		}
		if isCleanupConflict(err) {
			blocked = true
		} else if err != nil {
			retry = true
		}
	}
	if !a.cleanupBlocked.Swap(blocked) && blocked {
		diagnostics.Warn(ctx, "devices.cleanup", "skipped", diagnostics.Reason("conflict"))
	}
	return retry
}
