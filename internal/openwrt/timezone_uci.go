package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

// 绝对路径只加载已提交的配置. 另行检查默认 UCI 暂存区.
const zoneCursor = `
let uci = require("uci");
let config = uci.cursor();
if (!config.load("/etc/config/system")) exit(1);
let section = config.get_first("system", "system");
if (!section) exit(1);
let name = config.get("system", section, "zonename") || "";
let rule = config.get("system", section, "timezone") || "";
let pending = length(uci.cursor().changes("system")) > 0;
`

const zoneReadCode = zoneCursor + `
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
let list = bus.call("luci", "getTimezones", {});
if (bus.error() || !length(list)) exit(1);
let zones = {};
for (let key, info in list) {
    if (length(key) && type(info.tzstring) == "string" && length(info.tzstring))
        zones[key] = info.tzstring;
}
// LuCI 额外提供 UTC, OpenWrt system 的默认规则为 GMT0.
zones["UTC"] = "GMT0";
let fs = require("fs");
let tz = fs.readfile("/etc/TZ");
let path = "/usr/share/zoneinfo/" + replace(name || "UTC", " ", "_");
let active = (tz != null) ? (trim(tz) == (rule || "GMT0")) :
    (fs.readlink("/tmp/localtime") == path && fs.stat(path) != null);
printf("%J", {name, rule, pending, active, zones});
`

const zoneWriteCode = zoneCursor + zoneCommit

// system reload 会同时从 UCI 载入设备名. 等待内核和磁盘设备名一致后再恢复时区.
const zoneImportWriteCode = zoneCursor + `
let live = require("fs").readfile("/proc/sys/kernel/hostname");
if (live == null || trim(live) !== (config.get("system", section, "hostname") || "OpenWrt")) exit(1);
` + zoneCommit

const zoneCommit = `
if (pending) exit(1);
let update = json(require("fs").stdin.read("all"));
let prev = update[0], next = update[1];
if (name === next.name && rule === next.rule) exit(0);
// 其它服务已改动时区时保留其新值.
if (name !== prev.name || rule !== prev.rule) exit(1);
for (let key, value in {zonename: next.name, timezone: next.rule}) {
    if (value) {
        if (!config.set("system", section, key, value)) exit(1);
    } else if (config.get("system", section, key) != null && !config.delete("system", section, key)) {
        exit(1);
    }
}
if (!config.commit("system")) exit(1);
`

func (c *Client) readZones(ctx context.Context) (zoneState, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", zoneReadCode)
	var data statusBuffer
	cmd.Stdout = &data
	if err := c.runUCICommand(ctx, cmd); err != nil {
		return zoneState{}, errUnavailable
	}
	var state zoneState
	if json.Unmarshal(data, &state) != nil || len(state.Zones) == 0 {
		return zoneState{}, errResponse
	}
	return state, nil
}

func (c *Client) applyZone(ctx context.Context, prev, next zoneSetting, importing bool) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	data, err := json.Marshal([2]zoneSetting{prev, next})
	if err != nil {
		return errResponse
	}
	script := zoneWriteCode
	if importing {
		script = zoneImportWriteCode
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", script)
	cmd.Stdin = bytes.NewReader(data)
	if c.runUCICommand(ctx, cmd) != nil || c.run(exec.CommandContext(ctx, "/etc/init.d/system", "reload")) != nil {
		return errUnavailable
	}
	// 兼容精简镜像的 /etc/TZ 和安装 zoneinfo 后的 /tmp/localtime.
	state, err := c.readZones(ctx)
	if err != nil || state.zoneSetting != next || !state.Active {
		return errUnavailable
	}
	// crond 进程可能缓存本地时区. 时区更新和回滚时都让启用中的计划使用新规则.
	return c.ReloadCronTimezone(ctx)
}
