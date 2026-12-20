package openwrt

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// 新安装包含初始化. 已安装时先校验对应的操作, 再保存旧进程计数和修改配置.
func (c *Client) enableNLBW(ctx context.Context, fresh bool, expected string) error {
	status, err := c.nlbwStatus(ctx)
	if err != nil {
		return ErrTrafficConfig
	}
	state := status.check()
	if !fresh && (state == ErrTrafficConfig && expected != "monthly" ||
		state == ErrNLBWMismatch && expected != "mismatch" ||
		state == ErrNLBWStopped && expected != "stopped") {
		return ErrTrafficSetupChanged
	}
	migrate := fresh || state == ErrTrafficConfig
	action := "restart"
	switch {
	case migrate || state == ErrNLBWMismatch:
		// 先由旧进程向自己的目录提交计数. 保存失败时让旧进程继续运行, 等待用户重试.
		if a := status.Active; a != nil {
			if _, err := c.readNLBW(ctx, "-c", "commit"); err != nil {
				return ErrTrafficConfig
			}
			if !dailyInterval(a.Interval) && a.Dir == status.Dir {
				migrate = true
			}
		}
		if migrate {
			if err := c.configureNLBW(ctx, status, !fresh && dailyInterval(status.Interval)); err != nil {
				return err
			}
		}
	case state == ErrNLBWStopped:
		action = "start"
	default:
		// 运行配置正确时只需确认查询与自启. 查询中途配置发生变化, 留给下次重试.
		err = c.nlbwSocketStatus()
		if err == nil {
			_, err = c.TrafficDay(ctx, "")
		}
		if err == nil {
			action = ""
		} else if errors.Is(err, ErrNLBWMismatch) || errors.Is(err, ErrTrafficConfig) || errors.Is(err, ErrNLBWMissing) {
			return ErrTrafficSetupChanged
		} else if !errors.Is(err, ErrNLBWStopped) {
			return ErrTrafficStart
		} else if expected != "stopped" {
			return ErrTrafficSetupChanged
		}
	}
	start, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if action == "" {
		if c.run(exec.CommandContext(start, nlbwService, "enabled")) == nil {
			return nil
		}
		if expected != "stopped" {
			return ErrTrafficSetupChanged
		}
	}
	begin := time.Now()
	err = c.run(exec.CommandContext(start, nlbwService, "enable"))
	logStep(start, "traffic.enable", begin, err)
	if err != nil {
		return ErrTrafficStart
	}
	if action == "" {
		return nil
	}
	begin = time.Now()
	err = c.startNLBW(start, action)
	logStep(start, "traffic.start", begin, err)
	if errors.Is(err, ErrNLBWMismatch) {
		return err
	}
	if err != nil {
		return ErrTrafficStart
	}
	return nil
}

// procd 异步交接实例. 等待周期和目录一致且新服务能返回有效数据.
func (c *Client) startNLBW(ctx context.Context, action string) error {
	if err := c.run(exec.CommandContext(ctx, nlbwService, action)); err != nil {
		return err
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		daily, err := c.TrafficDaily(ctx)
		if err == nil && daily {
			if _, err = c.TrafficDay(ctx, ""); err == nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(err, ErrNLBWMismatch) {
				return err
			}
			return ctx.Err()
		case <-tick.C:
		}
	}
}
