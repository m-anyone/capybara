package openwrt

import (
	"context"
	"errors"
	"time"
)

// 从正式配置与内核读取原值. 单独检查默认暂存区, 保护仍在 LuCI 中编辑的 system 配置.
const hostnameCursor = `
let fs = require("fs"), uci = require("uci"), config = uci.cursor();
if (!config.load("/etc/config/system")) exit(1);
let section = config.get_first("system", "system");
if (!section) exit(1);
let configured = config.get("system", section, "hostname");
if (configured == null) configured = "";
let pending = length(uci.cursor().changes("system")) > 0;
let path = "/proc/sys/kernel/hostname";
let live = fs.readfile(path);
if (live == null || type(configured) != "string") exit(1);
let hostname = replace(live, /\n$/, "");
`

const hostnameReadCode = hostnameCursor + `
printf("%J", {hostname, configured, pending});
`

// 每步仅修改一个值. 即使其它程序绕过进程内写锁, 在写入前仍须匹配两处原值.
const hostnameWriteCode = `
let change = json(require("fs").stdin.read("all"));
let before = change[0], next = change[1];
` + hostnameCursor + `
if (pending) { print('"pending"'); exit(0); }
if (hostname !== before.hostname || configured !== before.configured) {
    print('"changed"'); exit(0);
}
if (next.configured !== configured) {
    if (next.hostname !== hostname) exit(1);
    if (next.configured === "") {
        if (!config.delete("system", section, "hostname")) exit(1);
    } else if (!config.set("system", section, "hostname", next.configured)) exit(1);
    if (!config.commit("system")) exit(1);
} else if (next.hostname !== hostname) {
    if (next.hostname !== configured) exit(1);
    if (!fs.writefile(path, next.hostname + "\n")) exit(1);
}
print('"ok"');
`

func (c *Client) readHostname(ctx context.Context, checkPending bool) (HostnameState, error) {
	var value struct {
		Hostname   string  `json:"hostname"`
		Configured *string `json:"configured"`
		Pending    *bool   `json:"pending"`
	}
	if err := c.runUCIScript(ctx, hostnameReadCode, nil, &value); err != nil {
		return HostnameState{}, err
	}
	if value.Configured == nil || value.Pending == nil {
		return HostnameState{}, errResponse
	}
	state := HostnameState{Hostname: value.Hostname, Configured: *value.Configured}
	if !state.Valid() {
		return HostnameState{}, errResponse
	}
	if checkPending && *value.Pending {
		return HostnameState{}, ErrHostnamePending
	}
	return state, nil
}

// 命令超时可能发生在写入之后. 使用独立的读取时限, 以两处实际值决定下一步.
func (c *Client) changeHostname(ctx context.Context, before, next HostnameState) (HostnameState, error) {
	var reply string
	start := time.Now()
	writeErr := c.runUCIScript(ctx, hostnameWriteCode, [2]HostnameState{before, next}, &reply)
	if writeErr == nil {
		switch reply {
		case "pending":
			return HostnameState{}, ErrHostnamePending
		case "changed":
			return HostnameState{}, ErrHostnameChanged
		}
	}
	current, err := c.readHostname(ctx, true)
	if err != nil && !errors.Is(err, ErrHostnamePending) {
		err = ErrHostnameUnconfirmed
	}
	if writeErr != nil || reply != "ok" || err != nil {
		logStep(ctx, "system.hostname_check", start, err)
	}
	return current, err
}
