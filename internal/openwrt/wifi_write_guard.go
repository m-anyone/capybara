package openwrt

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// 旧操作已经恢复, 当前请求的配置快照需由用户重新确认.
var ErrWiFiEditRecovered = fmt.Errorf("%w: previous WiFi edit recovered", ErrWiFiConflict)

// 先处理同一热点或网卡的无线重载. 网段由 UCI 从本次写入的同一份无线配置
// 中选出, 再单独读取关联记录, 隔离其他网段的损坏.
func (c *Client) guardedWiFiNetworks(ctx context.Context, change wifiChange) ([]string, error) {
	dir, err := c.wifiJournalDir(false)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, errUnavailable
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, errUnavailable
	}
	var names []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok {
			continue
		}
		if wifiManagedName.MatchString(name) {
			names = append(names, name)
		} else if change.Add == nil && name == change.reloadJournal().Name {
			target := []string{name}
			return nil, c.recoverBeforeWiFiWrite(ctx, target, target)
		}
	}
	return names, nil
}

// 热点写入只影响自己的接口. 改网卡或自动启用射频还会改变共享该设备的所有热点的恢复摘要.
const wifiWriteGuardCode = `
function guardWiFi(guarded, ap, changing) {
    if (!length(guarded)) return;
    let affected = [];
    if (ap && index(guarded, network(ap)) >= 0) push(affected, network(ap));
    for (let s in interfaces) {
        if (index(changing, s.device) < 0) continue;
        let name = network(s);
        if (index(guarded, name) >= 0 && index(affected, name) < 0) push(affected, name);
    }
    if (length(affected)) {
        printf("%J", {recover:affected});
        exit(0);
    }
}
`

// 调用方持有无线写锁. 本次写入始终停止, 多个关联热点分别尝试恢复,
// 任何一个仍在等待时都要唤醒后台重试.
func (c *Client) recoverBeforeWiFiWrite(ctx context.Context, guarded, affected []string) error {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	result := ErrWiFiEditRecovered
	state := WiFiRecovered
	var entries []wifiJournal
	for _, name := range affected {
		if !slices.Contains(guarded, name) {
			return errResponse
		}
		if ctx.Err() != nil {
			return ErrWiFiEditPending
		}
		if done, ok := c.wifiCleanup[name]; ok {
			state = max(state, c.finishWiFiJournal(ctx, &done))
			continue
		}
		j, err := c.pendingWiFiJournal(name)
		switch {
		case err != nil:
			state = max(state, journalFailure(err))
			result = errUnavailable
		case j == nil:
			result = ErrWiFiConflict
		default:
			entries = append(entries, *j)
		}
	}
	outcome, skipped := c.recoverWiFiEntries(ctx, entries)
	state = max(state, outcome)
	c.noteWiFiRecovery(state)
	if state == WiFiRetry {
		return ErrWiFiEditPending
	}
	if (state == WiFiBlocked || skipped) && result == ErrWiFiEditRecovered {
		return ErrWiFiConflict
	}
	return result
}
