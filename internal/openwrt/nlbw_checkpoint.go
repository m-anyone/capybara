package openwrt

import (
	"context"
	"time"
)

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
	// 临时存储仍可用于普通统计. 重置基准要求对应文件可以跨重启保留.
	if !persistentTrafficFS(before.Dir) {
		return ErrTrafficConfig
	}
	if _, err := c.readNLBW(ctx, "-c", "commit"); err != nil {
		return err
	}
	if err := verifyTrafficCheckpoint(ctx, before.Dir, day, mac, baseline); err != nil {
		return err
	}
	// 即使新进程沿用相同的目录, 它也可能已从较早的计数重新开始.
	after, err := c.activeNLBW(ctx)
	if err != nil {
		return err
	}
	if after != before {
		return ErrTrafficConfig
	}
	return ctx.Err()
}
