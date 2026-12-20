package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// 正式配置与 procd 在一次查询内读取. 只有能确认唯一实例及其参数时才允许判断配置差异.
const nlbwServiceCode = nlbwCursor + `
let dir = cfg.get("nlbwmon", id, "database_directory") || "/var/lib/nlbwmon";
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
let services = bus.call("service", "list", { name: "nlbwmon" });
if (bus.error() || type(services) !== "object") exit(1);
let all = services.nlbwmon?.instances || {};
if (type(all) !== "object" || length(all) > 1) exit(1);
let instance = all[keys(all)[0]];
if (length(all) && instance?.running !== true && instance?.running !== false) exit(1);
let cmd = instance?.command;
function option(flag) {
    let i = index(cmd, flag);
    if (i < 1 || rindex(cmd, flag) !== i || type(cmd[i+1]) !== "string" ||
        !length(cmd[i+1]) || substr(cmd[i+1], 0, 1) === "-") exit(1);
    return cmd[i+1];
}
let active = null;
if (instance?.running) {
    if (type(cmd) !== "array" || cmd[0] !== "/usr/sbin/nlbwmon" || !(instance.pid > 0)) exit(1);
    active = { dir: option("-o"), interval: option("-I"), pid: instance.pid };
}
`

const nlbwRuntimeCode = nlbwServiceCode + `
// 只有双方都交给 cron 管理时才检查积压. 自定义轮换参数保持原有统计能力.
if (active && cfg.get("nlbwmon", id, "database_generations") === "0") {
    let i = index(cmd, "-G");
    active.managed = i >= 1 && i === rindex(cmd, "-G") && cmd[i+1] === "0";
}
printf("%J", {dir, interval, active, stopped: !active});
`

type nlbwInstance struct {
	Dir, Interval string
	PID           int
	Managed       bool
}

type nlbwRuntime struct {
	Dir, Interval string
	Active        *nlbwInstance
	Stopped       bool
}

func validNLBWDir(dir string) bool {
	return filepath.IsAbs(dir) && filepath.Clean(dir) == dir && !strings.ContainsAny(dir, "\x00\r\n")
}

func (c *Client) nlbwStatus(ctx context.Context) (nlbwRuntime, error) {
	var status nlbwRuntime
	if err := ctx.Err(); err != nil {
		return status, err
	}
	if err := c.runUCIScript(ctx, nlbwRuntimeCode, nil, &status); err != nil {
		return status, err
	}
	status.Dir = strings.TrimRight(status.Dir, "/")
	if !validNLBWDir(status.Dir) || status.Interval == "" || status.Stopped != (status.Active == nil) {
		return status, errResponse
	}
	if a := status.Active; a != nil {
		a.Dir = strings.TrimRight(a.Dir, "/")
		if a.PID <= 0 || !validNLBWDir(a.Dir) || a.Interval == "" {
			return status, errResponse
		}
	}
	return status, nil
}

// 月度配置走原有的按天迁移流程. 已保存日配置时, 旧进程仍能返回有效的月度计数.
func (s nlbwRuntime) check() error {
	if !dailyInterval(s.Interval) {
		return ErrTrafficConfig
	}
	if s.Stopped {
		return ErrNLBWStopped
	}
	if s.Active.Dir != s.Dir || s.Active.Interval != s.Interval {
		return ErrNLBWMismatch
	}
	return nil
}

func (c *Client) activeNLBW(ctx context.Context) (nlbwInstance, error) {
	status, err := c.nlbwStatus(ctx)
	if err == nil {
		err = status.check()
	}
	if err != nil {
		return nlbwInstance{}, err
	}
	return *status.Active, nil
}

func (c *Client) TrafficDaily(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := c.nlbwExecutable(nlbwPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, ErrNLBWMissing
		}
		return false, errUnavailable
	}
	if _, err := c.activeNLBW(ctx); err != nil {
		if errors.Is(err, ErrTrafficConfig) {
			return false, nil
		}
		return false, err
	}
	if err := c.nlbwSocketStatus(); err != nil {
		return false, err
	}
	return true, nil
}
