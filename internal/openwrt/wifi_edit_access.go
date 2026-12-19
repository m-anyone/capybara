package openwrt

import (
	"context"
	"errors"
	"time"

	"capybara/internal/diagnostics"
)

func (c *Client) editManagedWiFi(ctx context.Context, change wifiChange, check wifiResult) error {
	name := check.Current
	probe, err := c.zoneScript(ctx, zoneChange{Name: name, Probe: true})
	if err != nil {
		return err
	}
	if probe.Existing == nil || check.Zone != nil && *probe.Existing != *check.Zone {
		return ErrWiFiConflict
	}
	old := *probe.Existing
	if expected := change.expectedAccess; expected != nil &&
		*expected != (WiFiAccessSnapshot{Gateway: old.Gateway, Internet: old.Internet, LAN: old.LAN, Admin: old.Admin}) {
		return ErrWiFiConflict
	}
	if check.Initial == "" || check.Planned == "" {
		return errResponse
	}
	next := old
	next.Internet = change.Internet
	if change.LAN != nil {
		next.LAN = *change.LAN
	}
	if change.Admin != nil {
		next.Admin = *change.Admin
	}
	if c.managementPorts != "" {
		next.Ports = c.managementPorts
	}
	j := wifiJournal{Action: "edit", Name: name, Zone: old, Edit: &wifiEditJournal{
		Target: next, Before: editDigest(check.Initial), After: editDigest(check.Planned),
	}}
	if previous, err := c.pendingWiFiJournal(name); err != nil {
		return errUnavailable
	} else if previous != nil {
		// 先处理先前未完成的编辑. 重新读取页面后使用恢复后的权限快照.
		if previous.Edit != nil {
			if err := c.resumeWiFiEdit(ctx, *previous); err != nil {
				return err
			}
		}
		return ErrWiFiConflict
	}
	if next == old && j.Edit.Before == j.Edit.After {
		return nil
	}
	// 写入前校验最终策略, 包括有线 LAN 仍桥接其它热点的情况.
	if _, err := c.zoneScript(ctx, zoneChange{Name: name, Before: &old, After: &next, Wireless: check.Before, Validate: true}); err != nil {
		return err
	}
	if err := c.beginWiFiJournal(ctx, j); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	safe := j.restricted()
	if old != safe {
		if err := c.commitZone(ctx, zoneChange{Name: name, Before: &old, After: &safe, Wireless: check.Before}); err != nil {
			return c.deferWiFiEdit(ctx, err)
		}
	}
	// 无线写入时再次核对原文件和当前的过渡策略. 新密码和频段在同一笔 UCI 提交中生效.
	if j.Edit.Before != j.Edit.After {
		change.Current, change.Target, change.Expect, change.GroupTag = name, name, check.Before, check.GroupTag
		change.Internet, change.LAN, change.Admin = safe.Internet, &safe.LAN, &safe.Admin
		if err := c.commitWiFi(ctx, change, c, &j); err != nil {
			// 明确的失败可在内存回滚后恢复原权限. 结果不明时由下次核对决定恢复方向.
			state, readErr := c.readWiFiEdit(ctx, j)
			if readErr == nil && state.Snapshot == j.Edit.Before && !errors.Is(err, ErrWiFiRollback) {
				if undo := c.finishWiFiEdit(ctx, j, state, old); undo == nil {
					return err
				}
			}
			return c.deferWiFiEdit(ctx, err)
		}
	}
	state, err := c.readWiFiEdit(ctx, j)
	if err != nil || state.Snapshot != j.Edit.After || state.Zone != safe {
		if err == nil {
			err = ErrWiFiConflict
		}
		return c.deferWiFiEdit(ctx, err)
	}
	return c.finishWiFiEdit(ctx, j, state, next)
}

func (c *Client) deferWiFiEdit(ctx context.Context, err error) error {
	diagnostics.Warn(ctx, "wifi.edit_recovery", "retry", diagnostics.Reason(stepReason(ctx, err)))
	return ErrWiFiEditPending
}
