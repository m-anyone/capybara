package openwrt

import (
	"context"
	"errors"
	"os"
	"time"

	"capybara/internal/diagnostics"
)

// 多网段合并状态时优先完成可重试的任务, 再提示需要人工核对的记录.
type WiFiRecovery uint8

const (
	WiFiRecovered WiFiRecovery = iota
	WiFiBlocked
	WiFiRetry
)

// WiFiRecoveryStatus 只读最近一次核对结果, 页面查询无需等待系统命令和无线写锁.
func (c *Client) WiFiRecoveryStatus() WiFiRecovery {
	return WiFiRecovery(c.wifiRecovery.Load())
}

// 局部写入只更新新发现的问题, 完整扫描后再清除其它网段的告警.
func (c *Client) noteWiFiRecovery(state WiFiRecovery) {
	c.wifiRecovery.Store(uint32(max(c.WiFiRecoveryStatus(), state)))
}

func journalFailure(err error) WiFiRecovery {
	if errors.Is(err, os.ErrInvalid) || errors.Is(err, ErrWiFiConflict) {
		return WiFiBlocked
	}
	return WiFiRetry
}

// RecoverWiFi 在核验管理防火墙前运行. 启动核对和后台重试使用相同的恢复流程.
func (c *Client) RecoverWiFi(ctx context.Context) WiFiRecovery {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	case <-ctx.Done():
		c.wifiRecovery.Store(uint32(WiFiRetry))
		return WiFiRetry
	}
	return c.recoverWiFiLocked(ctx)
}

// RetryWiFi 在后台执行, 正在写入时让下一轮再核对.
func (c *Client) RetryWiFi(ctx context.Context) WiFiRecovery {
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	default:
		return WiFiRetry
	}
	return c.recoverWiFiLocked(ctx)
}

func (c *Client) recoverWiFiLocked(ctx context.Context) WiFiRecovery {
	state := WiFiRecovered
	// 删除文件后目录同步也可能失败. 即使记录已从目录消失, 仍重试同步.
	for _, j := range c.wifiCleanup {
		state = max(state, c.finishWiFiJournal(ctx, &j))
	}
	entries, err := c.wifiJournals()
	if err != nil {
		state = max(state, journalFailure(err))
		diagnostics.Warn(ctx, "wifi.recover", "failed", diagnostics.Reason("wifi_storage"))
	}
	outcome, _ := c.recoverWiFiEntries(ctx, entries)
	state = max(state, outcome)
	c.wifiRecovery.Store(uint32(state))
	return state
}

// 编辑先按网段核对, 新增和删除共享一次网络及无线重载. 管理员接管的旧编辑
// 可以结束后台恢复, 同时让当前受影响的写请求返回配置冲突.
func (c *Client) recoverWiFiEntries(ctx context.Context, entries []wifiJournal) (state WiFiRecovery, skipped bool) {
	networks := entries[:0]
	var reloads []wifiJournal
	for _, j := range entries {
		if ctx.Err() != nil {
			return WiFiRetry, skipped
		}
		if _, cleaning := c.wifiCleanup[j.Name]; cleaning {
			continue
		}
		if j.Reload != nil {
			reloads = append(reloads, j)
			continue
		}
		if j.Edit == nil {
			networks = append(networks, j)
			continue
		}
		err := c.resumeWiFiEdit(ctx, j)
		if errors.Is(err, ErrWiFiConflict) {
			skipped = true
		} else if err != nil {
			state = WiFiRetry
		}
		if _, cleaning := c.wifiCleanup[j.Name]; cleaning {
			state = WiFiRetry
		}
	}
	if len(networks) > 0 {
		state = max(state, c.recoverWiFiNetworks(ctx, networks))
	}
	if len(reloads) > 0 {
		// 网段恢复负责在防火墙检查通过后重载全部无线. 同一轮其它任务只核验运行状态.
		state = max(state, c.recoverWiFiReloads(ctx, reloads, len(networks) == 0))
	}
	return state, skipped
}
