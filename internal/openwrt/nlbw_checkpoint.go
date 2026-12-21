package openwrt

import (
	"context"
	"os/exec"
	"time"
)

// SaveTrafficForUpgrade 在备份前保存受管目录中仍在内存的计数. 固件安装已独占配置锁.
func (c *Client) SaveTrafficForUpgrade(ctx context.Context) error {
	return c.saveTrafficForUpgrade(ctx, persistentTrafficFS)
}

func (c *Client) saveTrafficForUpgrade(ctx context.Context, persistent func(string) bool) error {
	if c.nlbwExecutable(nlbwPath) != nil || c.nlbwExecutable(nlbwService) != nil || c.nlbwSocketStatus() != nil {
		return ctx.Err()
	}
	before, err := c.activeNLBW(ctx)
	if err != nil || !managedTrafficDir(before.Dir) || !persistent(before.Dir) {
		return ctx.Err()
	}
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if c.run(exec.CommandContext(check, nlbwService, "enabled")) != nil {
		return ctx.Err()
	}
	if _, err := c.readNLBW(ctx, "-c", "commit"); err != nil {
		return err
	}
	// 统计服务可由管理员独立重载, 交接前确认提交的是同一实例的历史.
	if after, err := c.activeNLBW(ctx); err != nil || after != before {
		return ErrTrafficConfig
	}
	return ctx.Err()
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
