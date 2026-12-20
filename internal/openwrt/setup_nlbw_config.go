package openwrt

import (
	"context"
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

// 只更新五个归档选项, 保留已有 local_network 等设置.
// 将月度归档与新的每日归档分目录存放, 防止守护进程轮换或合并同名历史.
const nlbwConfigureCode = nlbwCursor + `
let fs = require("fs");
let expected = json(fs.stdin.read("all"));
let old = replace(cfg.get("nlbwmon", id, "database_directory") || "/var/lib/nlbwmon", /\/+$/, "");
if (interval !== expected.interval || old !== expected.dir) exit(1);
let dir = null;
for (let path in ["/etc/nlbwmon-data", "/etc/nlbwmon-daily"]) {
    if (path !== old && !fs.lstat(path)) {
        dir = path;
        break;
    }
}
if (!dir) exit(1);
let options = expected.keepDaily ? {
    database_directory: dir,
    database_generations: "0"
} : {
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

// 月度进程仍占用日配置指定的目录时, 原目录留给月度历史, 新目录沿用用户的日周期.
func (c *Client) configureNLBW(ctx context.Context, status nlbwRuntime, keepDaily bool) error {
	start := time.Now()
	input := map[string]any{"interval": status.Interval, "dir": status.Dir, "keepDaily": keepDaily}
	err := c.runUCIScript(ctx, nlbwConfigureCode, input, nil)
	logStep(ctx, "traffic.configure", start, err)
	if err != nil {
		return ErrTrafficConfig
	}
	return nil
}
