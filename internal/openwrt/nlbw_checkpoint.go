package openwrt

import (
	"context"
	"path/filepath"
	"strings"
	"time"
)

const nlbwCheckpointCode = nlbwInstanceCode + `
printf("%J", {dir, interval, pid:instance.pid});
`

type nlbwInstance struct {
	Dir, Interval string
	PID           int
}

func (c *Client) activeNLBW(ctx context.Context) (nlbwInstance, error) {
	var active nlbwInstance
	if err := c.runUCIScript(ctx, nlbwCheckpointCode, nil, &active); err != nil {
		return active, err
	}
	active.Dir = strings.TrimRight(active.Dir, "/")
	if active.PID <= 0 || !dailyInterval(active.Interval) || !filepath.IsAbs(active.Dir) ||
		filepath.Clean(active.Dir) != active.Dir || strings.ContainsAny(active.Dir, "\x00\r\n") ||
		!persistentTrafficFS(active.Dir) {
		return active, ErrTrafficConfig
	}
	return active, nil
}

// CommitTraffic 请求守护进程保存本期共享数据. 目标设备的计数经文件核验后才可用作重置基准.
func (c *Client) CommitTraffic(ctx context.Context, day, mac string, baseline Traffic) error {
	if _, err := time.Parse(time.DateOnly, day); err != nil || mac == "" || DeviceMAC(mac) != mac {
		return errResponse
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	before, err := c.activeNLBW(ctx)
	if err != nil {
		return err
	}
	if _, err := c.readNLBW(ctx, nlbwPath, "-c", "commit"); err != nil {
		return err
	}
	if err := verifyTrafficCheckpoint(ctx, before.Dir, day, mac, baseline); err != nil {
		return err
	}
	// 即使新进程沿用相同的目录, 它也可能已从较早的计数重新开始.
	after, err := c.activeNLBW(ctx)
	if err != nil || after != before {
		return ErrTrafficConfig
	}
	return ctx.Err()
}
