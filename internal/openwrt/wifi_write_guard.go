package openwrt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// 旧操作已经恢复, 当前请求的配置快照需由用户重新确认.
var ErrWiFiEditRecovered = fmt.Errorf("%w: previous WiFi edit recovered", ErrWiFiConflict)

// 仅列出恢复记录对应的网段. 持有 wifiWrites 期间, 由 UCI 从本次写入的
// 同一份无线配置中选出受影响的网段, 再单独读取记录, 隔离其他网段的损坏.
func (c *Client) guardedWiFiNetworks() ([]string, error) {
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
		if name, ok := strings.CutSuffix(entry.Name(), ".json"); ok && wifiManagedName.MatchString(name) {
			names = append(names, name)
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
	for _, name := range affected {
		if !slices.Contains(guarded, name) {
			return errResponse
		}
		if ctx.Err() != nil {
			return ErrWiFiEditPending
		}
		j, err := c.pendingWiFiJournal(name)
		switch {
		case err != nil:
			err = errUnavailable
		case j == nil || j.Edit == nil:
			err = ErrWiFiConflict
		default:
			err = c.resumeWiFiEdit(ctx, *j)
		}
		if errors.Is(err, ErrWiFiEditPending) || err != nil && result == ErrWiFiEditRecovered {
			result = err
		}
	}
	return result
}
