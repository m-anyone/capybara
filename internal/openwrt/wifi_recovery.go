package openwrt

import (
	"context"
	"errors"
	"os"
	"time"

	"capybara/internal/diagnostics"
)

func (c *Client) beginWiFiJournal(ctx context.Context, j wifiJournal) error {
	if err := c.saveWiFiJournal(j); err != nil {
		if errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrInvalid) {
			diagnostics.Warn(ctx, "wifi.journal", "failed", diagnostics.Reason("conflict"))
			return ErrWiFiConflict
		}
		diagnostics.Error(ctx, "wifi.journal", "failed", diagnostics.Reason("wifi_storage"))
		return errUnavailable
	}
	return nil
}

func (c *Client) finishWiFiJournal(ctx context.Context, j *wifiJournal) {
	if j != nil && c.clearWiFiJournal(*j) != nil {
		// 配置已生效, 清理失败的记录留到下次启动再核对.
		diagnostics.Warn(ctx, "wifi.journal", "retry", diagnostics.Reason("wifi_storage"))
	}
}

// RecoverWiFi 在管理防火墙校验前运行. 与普通 WiFi 和自定义 host 写操作保持同样的加锁顺序.
// 单个网段的配置冲突留给管理员核对, 其它网段独立恢复.
func (c *Client) RecoverWiFi(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	case <-ctx.Done():
		return
	}
	pending, err := c.wifiJournals()
	if err != nil {
		diagnostics.Warn(ctx, "wifi.recover", "failed", diagnostics.Reason("wifi_storage"))
	}
	// 编辑按网段逐一核对, commitZone 会自行取得 DHCP 写锁.
	networks := pending[:0]
	for _, j := range pending {
		if j.Edit == nil {
			networks = append(networks, j)
			continue
		}
		if ctx.Err() == nil {
			_ = c.resumeWiFiEdit(ctx, j)
		}
	}
	pending = networks
	if len(pending) == 0 {
		return
	}
	select {
	case dhcpWrites <- struct{}{}:
		defer func() { <-dhcpWrites }()
	case <-ctx.Done():
		return
	}

	// 也覆盖仅服务进程退出的情况. 先确保当前无线引用已经落盘, 再清理其余配置.
	if c.syncWiFiConfig("wireless") != nil {
		diagnostics.Error(ctx, "wifi.recover", "retry", diagnostics.Reason("wifi_storage"))
		return
	}
	type resolved struct {
		journal wifiJournal
		action  string
	}
	var ready []resolved
	for _, j := range pending {
		if ctx.Err() != nil {
			break
		}
		var reply struct{ State string }
		err := c.runUCIScript(ctx, wifiReconcileCode, j, &reply)
		switch {
		case err != nil:
			diagnostics.Warn(ctx, "wifi.recover", "retry", diagnostics.Reason(stepReason(ctx, err)))
		case reply.State == "removed":
			ready = append(ready, resolved{j, "wifi.cleanup"})
		case reply.State == "retained":
			ready = append(ready, resolved{j, "wifi.retain"})
		default:
			diagnostics.Warn(ctx, "wifi.recover", "failed", diagnostics.Reason("conflict"))
		}
	}
	if len(ready) == 0 {
		return
	}
	// 进程可能在上一次提交和重载之间退出. 即使 UCI 已一致, 仍需要让运行状态跟上.
	if err := c.syncWiFiConfig("network", "dhcp", "firewall"); err != nil {
		diagnostics.Error(ctx, "wifi.recover", "retry", diagnostics.Reason("wifi_storage"))
		return
	}
	if err := c.reloadZone(ctx, true); err != nil || c.reloadWiFi(ctx) != nil {
		diagnostics.Warn(ctx, "wifi.recover", "retry", diagnostics.Reason("command"))
		return
	}
	for _, item := range ready {
		diagnostics.Info(ctx, item.action, "success")
		c.finishWiFiJournal(ctx, &item.journal)
	}
}
