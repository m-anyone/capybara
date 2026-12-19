package openwrt

import (
	"context"
	"errors"
	"time"

	"capybara/internal/diagnostics"
)

// 重载命令返回时 netifd 可能仍在启动 AP. 确认所有目标接口后才允许放宽访问.
func (c *Client) waitWiFiEdit(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	for {
		if err := c.verifyWiFiEditRuntime(ctx, name); err == nil || !errors.Is(err, errUnavailable) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (c *Client) finishWiFiEdit(ctx context.Context, j wifiJournal, state wifiEditState, want wifiZone) error {
	safe := j.restricted()
	if want != safe {
		// 放行失败后继续复用已重载的接口. 后台每轮只检查一次, 及时释放无线写锁.
		waiting := c.wifiWaiting[j.Name] == state.Snapshot
		if c.wifiWaiting == nil {
			c.wifiWaiting = make(map[string]string)
		}
		c.wifiWaiting[j.Name] = state.Snapshot
		if waiting {
			if err := c.verifyWiFiEditRuntime(ctx, j.Name); err != nil {
				return ErrWiFiEditPending
			}
		} else if err := c.waitWiFiEdit(ctx, j.Name); err != nil {
			return c.deferWiFiEdit(ctx, err)
		}
		// 放行时用刚才核对过的正式无线文件做并发保护. 额外的防火墙修改由 UCI 脚本核对.
		err := c.commitZone(ctx, zoneChange{Name: j.Name, Before: &safe, After: &want, Wireless: state.Wireless})
		if err != nil {
			// 防火墙可能已经提交但重载失败. 原样核对新策略后才允许退回较严格的策略.
			if !errors.Is(err, ErrWiFiConflict) && !errors.Is(err, ErrWiFiSharedLAN) {
				rescue, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				defer cancel()
				undo := c.commitZone(rescue, zoneChange{Name: j.Name, Before: &want, After: &safe, Wireless: state.Wireless, Undo: true})
				if undo != nil {
					diagnostics.Error(ctx, "wifi.network_rollback", "failed", diagnostics.Reason(stepReason(rescue, undo)))
				}
			}
			return c.deferWiFiEdit(ctx, err)
		}
	}
	delete(c.wifiWaiting, j.Name)
	c.finishWiFiJournal(ctx, &j)
	return nil
}

// 调用方持有无线写锁. 用 UCI 中同一次原子提交的所有频段判断方向,
// 仅编辑权限时两份摘要相同, 继续应用用户已确认的目标策略.
func (c *Client) resumeWiFiEdit(ctx context.Context, j wifiJournal) error {
	state, err := c.readWiFiEdit(ctx, j)
	if errors.Is(err, ErrWiFiConflict) {
		// 网段已由管理员另行编辑, 结束过期的恢复操作并保留现场.
		diagnostics.Warn(ctx, "wifi.edit_recovery", "skipped", diagnostics.Reason("conflict"))
		delete(c.wifiWaiting, j.Name)
		c.finishWiFiJournal(ctx, &j)
		return err
	}
	if err != nil {
		return c.deferWiFiEdit(ctx, err)
	}
	want := j.Zone
	if state.Snapshot == j.Edit.After {
		want = j.Edit.Target
	}
	safe := j.restricted()
	if c.wifiWaiting[j.Name] == state.Snapshot && state.Zone == safe {
		return c.completeWiFiRecovery(ctx, j, state, want)
	}
	delete(c.wifiWaiting, j.Name)
	// 上一次进程可能在提交后, 通知防火墙或无线服务前退出. 先收紧并重载, 再核验实际接口.
	if err := c.commitZone(ctx, zoneChange{Name: j.Name, Before: &state.Zone, After: &safe, Wireless: state.Wireless}); err != nil {
		return c.deferWiFiEdit(ctx, err)
	}
	if j.Edit.After != j.Edit.Before {
		if c.syncWiFiConfig("wireless") != nil {
			return c.deferWiFiEdit(ctx, errUnavailable)
		}
		if err := c.reloadWiFi(ctx); err != nil {
			return c.deferWiFiEdit(ctx, err)
		}
	}
	return c.completeWiFiRecovery(ctx, j, state, want)
}

func (c *Client) completeWiFiRecovery(ctx context.Context, j wifiJournal, state wifiEditState, want wifiZone) error {
	if err := c.finishWiFiEdit(ctx, j, state, want); err != nil {
		return err
	}
	diagnostics.Info(ctx, "wifi.edit_recovery", "recovered")
	return nil
}

// RetryWiFiEdits 在服务启动和异步重试期间调用. 同一份记录始终只由一个写操作处理.
func (c *Client) RetryWiFiEdits(ctx context.Context) bool {
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	default:
		return true
	}
	entries, err := c.wifiJournals()
	retry := err != nil
	for _, j := range entries {
		if j.Edit == nil {
			continue
		}
		if ctx.Err() != nil {
			return true
		}
		if err := c.resumeWiFiEdit(ctx, j); err != nil && !errors.Is(err, ErrWiFiConflict) {
			retry = true
		}
	}
	return retry
}
