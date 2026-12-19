package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// nlbw -t 读取运行中的进程所用目录. 清理前同时核对盘上配置和 procd 参数,
// 防止在配置切换期间将一个目录的结果用于另一个目录.
const nlbwRetentionCode = nlbwCursor + `
let dir = cfg.get("nlbwmon", id, "database_directory");
if (cfg.get("nlbwmon", id, "database_generations") !== "0") exit(1);
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
let services = bus.call("service", "list", { name: "nlbwmon" });
if (bus.error() || !services.nlbwmon) exit(1);
let all = services.nlbwmon.instances;
if (length(all) !== 1) exit(1);
let instance = all[keys(all)[0]], cmd = instance.command;
if (!instance.running || cmd[0] !== "/usr/sbin/nlbwmon") exit(1);
for (let flag, value in { "-o": dir, "-I": interval, "-G": "0" }) {
    let i = index(cmd, flag);
    if (i < 1 || rindex(cmd, flag) !== i || cmd[i+1] !== value) exit(1);
}
printf("%J", { dir, interval });
`

func managedTrafficDir(dir string) bool {
	return dir == "/etc/nlbwmon-data" || dir == "/etc/nlbwmon-daily"
}

func (c *Client) retentionDir(ctx context.Context) (string, error) {
	var config struct{ Dir, Interval string }
	if err := c.runUCIScript(ctx, nlbwRetentionCode, nil, &config); err != nil {
		return "", err
	}
	if !managedTrafficDir(config.Dir) || !dailyInterval(config.Interval) {
		return "", ErrTrafficConfig
	}
	return config.Dir, nil
}

func (c *Client) TrafficFingerprint(ctx context.Context, day string) (string, error) {
	dir, err := c.retentionDir(ctx)
	if err != nil {
		return "", err
	}
	return inspectTrafficFile(ctx, dir, day, "", nil)
}

// VerifyTrafficDay 在提交前核对原件的内容和设备统计, 识别 nlbw 查询成功但只返回部分记录的情况.
func (c *Client) VerifyTrafficDay(ctx context.Context, day, fingerprint string, rows map[string]Traffic) error {
	if fingerprint == "" || rows == nil {
		return errResponse
	}
	dir, err := c.retentionDir(ctx)
	if err != nil {
		return err
	}
	after, err := inspectTrafficFile(ctx, dir, day, "", rows)
	if err != nil {
		return err
	}
	if fingerprint != after {
		return errResponse
	}
	return nil
}

// RemoveTrafficDay 由归档任务在 SQLite 提交后调用. 重试清理时仍需比对已提交的指纹.
func (c *Client) RemoveTrafficDay(ctx context.Context, day, fingerprint string) error {
	if fingerprint == "" {
		return errResponse
	}
	dir, err := c.retentionDir(ctx)
	if err != nil {
		return err
	}
	_, err = inspectTrafficFile(ctx, dir, day, fingerprint, nil)
	return err
}

const maxTrafficFile = 64 << 20

// 同一日期应当只有一种格式. 保留同名冲突和链接, 以便先由管理员核对.
func trafficFile(root *os.Root, date string) (string, os.FileInfo, error) {
	var name string
	var info os.FileInfo
	for _, suffix := range []string{".db", ".db.gz"} {
		entry, err := root.Lstat(date + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || info != nil || !entry.Mode().IsRegular() || !trafficOwner(entry) ||
			entry.Size() > maxTrafficFile || entry.Sys().(*syscall.Stat_t).Nlink != 1 {
			return "", nil, errResponse
		}
		name, info = date+suffix, entry
	}
	if info == nil {
		return "", nil, os.ErrNotExist
	}
	return name, info, nil
}

func trafficOwner(info os.FileInfo) bool {
	return info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0022 == 0
}

// 只处理受信目录内的固定日期文件. removeIf 为空时仅读取指纹.
func inspectTrafficFile(ctx context.Context, dir, day, removeIf string, rows map[string]Traffic) (string, error) {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil || t.Year() < 2000 || t.Year() > 3000 {
		return "", errResponse
	}
	parent, err := os.Lstat(filepath.Dir(dir))
	if err != nil || !parent.IsDir() || !trafficOwner(parent) {
		return "", os.ErrPermission
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !trafficOwner(info) {
		return "", os.ErrPermission
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		return "", os.ErrPermission
	}
	date := t.Format("20060102")
	name, before, err := trafficFile(root, date)
	if err != nil {
		return "", err
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(opened, before) {
		return "", errResponse
	}
	fingerprint, err := hashTrafficFile(f, date, rows)
	if err != nil {
		return "", err
	}
	// 持有原文件和目录的描述符, 删除前再确认唯一文件仍是读取过的那个.
	current, after, err := trafficFile(root, date)
	if err != nil || name != current || !os.SameFile(before, after) || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) || removeIf != "" && removeIf != fingerprint {
		return "", errResponse
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if removeIf == "" {
		return fingerprint, nil
	}
	handle, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer handle.Close()
	if err := root.Remove(name); err != nil {
		return "", err
	}
	return fingerprint, handle.Sync()
}
