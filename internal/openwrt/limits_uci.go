package openwrt

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
)

const (
	MaxDeviceLimits = 256
	LimitConfigPath = "/etc/config/capybara"
)

// 设备列表与限速编辑按相同规则读取 UCI 中的带宽值.
const deviceLimitHelpers = `
function deviceLimit(s) {
    if (type(s.mac) !== "string" || type(s.upload) !== "string" || type(s.download) !== "string" ||
        !match(s.upload, /^(0|[1-9][0-9]{0,7})$/) || !match(s.download, /^(0|[1-9][0-9]{0,7})$/)) return null;
    return {mac:s.mac, upload:int(s.upload), download:int(s.download)};
}
`

// 配置以 OpenWrt UCI 为准, 仅在用户首次保存限速时创建专用配置文件.
const limitsCursor = deviceLimitHelpers + `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let path = "/etc/config/capybara", rows = [], ids = [];
let source = fs.readfile(path);
if (source != null) {
    if (!cfg.load(path)) exit(1);
    cfg.foreach("capybara", "device_limit", function(s) {
        let row = deviceLimit(s);
        if (!row) exit(1);
        push(ids, s[".name"]);
        push(rows, row);
    });
    sort(rows, (a, b) => a.mac < b.mac ? -1 : a.mac > b.mac ? 1 : 0);
} else if (fs.lstat(path)) exit(1);
`

const limitsReadCode = limitsCursor + `
// 遇到并行的 UCI 暂存修改时保留现有入口, 等待正式配置稳定后再核对.
if (length(uci.cursor().changes("capybara")) || fs.readfile(path) !== source) exit(1);
printf("%J", rows);
`

const limitsWriteCode = limitsCursor + `
let update = json(fs.stdin.read("all"));
function pending() { return length(uci.cursor().changes("capybara")) > 0; }
if (pending() || length(rows) !== length(update.previous)) exit(1);
for (let i=0; i<length(rows); i++) {
    let a = rows[i], b = update.previous[i];
    if (a.mac !== b.mac || a.upload !== b.upload || a.download !== b.download) exit(1);
}
if (source == null) {
    let file = fs.open(path, "wx", 384);
    if (!file) exit(1);
    file.close();
    source = "";
    if (!cfg.load(path)) exit(1);
}
for (let id in ids)
    if (!cfg.delete("capybara", id)) exit(1);
for (let row in update.next) {
    let id = cfg.add("capybara", "device_limit");
    if (!id || !cfg.set("capybara", id, "mac", row.mac) ||
        !cfg.set("capybara", id, "upload", sprintf("%d", row.upload)) ||
        !cfg.set("capybara", id, "download", sprintf("%d", row.download))) exit(1);
}
if (pending() || fs.readfile(path) !== source || !cfg.commit("capybara")) exit(1);
printf("%J", {state:"ok"});
`

func validLimits(rows []DeviceLimit) bool {
	if len(rows) > MaxDeviceLimits {
		return false
	}
	for i, row := range rows {
		if !ValidDeviceLimit(row) || row.Upload == 0 && row.Download == 0 || i > 0 && rows[i-1].MAC >= row.MAC {
			return false
		}
	}
	return true
}

func (c *Client) readLimits(ctx context.Context) ([]DeviceLimit, error) {
	info, err := c.stat(LimitConfigPath)
	if errors.Is(err, os.ErrNotExist) {
		return []DeviceLimit{}, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errUnavailable
	}
	var rows []DeviceLimit
	if err := c.runUCIScript(ctx, limitsReadCode, nil, &rows); err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b DeviceLimit) int { return strings.Compare(a.MAC, b.MAC) })
	if rows == nil || !validLimits(rows) {
		return nil, errResponse
	}
	return rows, nil
}

func (c *Client) writeLimits(ctx context.Context, prev, next []DeviceLimit) error {
	if !validLimits(next) {
		return ErrInvalidLimit
	}
	update := struct {
		Previous []DeviceLimit `json:"previous"`
		Next     []DeviceLimit `json:"next"`
	}{prev, next}
	var reply struct{ State string }
	if err := c.runUCIScript(ctx, limitsWriteCode, update, &reply); err != nil {
		return err
	}
	if reply.State != "ok" {
		return errResponse
	}
	return nil
}
