package openwrt

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"time"
)

// 仅加载正式配置. UCI 有暂存修改时保留给用户继续处理.
const nlbwCursor = `
let uci = require("uci"), cfg = uci.cursor();
if (length(uci.cursor().changes("nlbwmon")) || !cfg.load("/etc/config/nlbwmon")) exit(1);
let id = cfg.get_first("nlbwmon", "nlbwmon");
if (!id) exit(1);
let interval = cfg.get("nlbwmon", id, "database_interval") || "1";
`

const nlbwIntervalCode = nlbwCursor + `print(interval);`

// 只更新五个归档选项, 保留已有 local_network 等设置.
// 将月度归档与新的每日归档分目录存放, 防止守护进程轮换或合并同名历史.
const nlbwConfigureCode = nlbwCursor + `
let fs = require("fs");
if (interval !== fs.stdin.read("all")) exit(1);
let old = replace(cfg.get("nlbwmon", id, "database_directory") || "", /\/+$/, "");
let dir = null;
for (let path in ["/etc/nlbwmon-data", "/etc/nlbwmon-daily"]) {
    if (path !== old && !fs.lstat(path)) {
        dir = path;
        break;
    }
}
if (!dir) exit(1);
let options = {
    database_interval: "2020-01-01/1",
    database_directory: dir,
    database_generations: "0",
    commit_interval: "1h",
    refresh_interval: "2s"
};
for (let key, value in options)
    if (!cfg.set("nlbwmon", id, key, value)) exit(1);
if (length(uci.cursor().changes("nlbwmon")) || !cfg.commit("nlbwmon")) exit(1);
let disk = uci.cursor();
if (!disk.load("/etc/config/nlbwmon")) exit(1);
let saved = disk.get_first("nlbwmon", "nlbwmon");
if (!saved) exit(1);
for (let key, value in options)
    if (disk.get("nlbwmon", saved, key) !== value) exit(1);
`

func (c *Client) enableNLBW(ctx context.Context, fresh bool) error {
	interval, err := c.readNLBW(ctx, "/usr/bin/ucode", "-e", nlbwIntervalCode)
	if err != nil || len(interval) == 0 {
		return ErrTrafficConfig
	}
	action := "restart"
	if fresh || !dailyInterval(string(interval)) {
		// 先让守护进程将旧周期计数提交到原归档目录, 再切换配置.
		if !fresh {
			if err := c.nlbwSocketStatus(); err == nil {
				if _, err := c.readNLBW(ctx, nlbwPath, "-c", "commit"); err != nil {
					return ErrTrafficConfig
				}
			} else if !errors.Is(err, ErrNLBWStopped) {
				return ErrTrafficStart
			}
		}
		write, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		cmd := exec.CommandContext(write, "/usr/bin/ucode", "-e", nlbwConfigureCode)
		cmd.Stdin = bytes.NewReader(interval)
		start := time.Now()
		err := c.runUCICommand(write, cmd)
		logStep(write, "traffic.configure", start, err)
		if err != nil {
			return ErrTrafficConfig
		}
	} else {
		// 已按日归档时保留用户配置. 只有服务停止或无响应才重新启动.
		daily, err := c.TrafficDaily(ctx)
		if errors.Is(err, ErrNLBWStopped) {
			action = "start"
		} else if err != nil || !daily {
			return ErrTrafficConfig
		} else if _, err := c.TrafficDay(ctx, ""); err == nil {
			return nil
		} else if !errors.Is(err, ErrNLBWStopped) {
			return ErrTrafficStart
		}
	}
	start, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	begin := time.Now()
	err = c.run(exec.CommandContext(start, nlbwService, "enable"))
	logStep(start, "traffic.enable", begin, err)
	if err != nil {
		return ErrTrafficStart
	}
	begin = time.Now()
	err = c.startNLBW(start, action)
	logStep(start, "traffic.start", begin, err)
	if err != nil {
		return ErrTrafficStart
	}
	return nil
}

// procd 会异步启动守护进程. 确认周期与实际查询正常后才报告成功.
func (c *Client) startNLBW(ctx context.Context, action string) error {
	if err := c.run(exec.CommandContext(ctx, nlbwService, action)); err != nil {
		return err
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		if daily, err := c.TrafficDaily(ctx); err == nil && daily {
			if _, err := c.TrafficDay(ctx, ""); err == nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
