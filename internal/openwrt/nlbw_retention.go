package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// 读取和归档都要核对正式配置与 procd 参数, 防止在配置切换期间混用不同的数据库.
const nlbwInstanceCode = nlbwCursor + `
let dir = cfg.get("nlbwmon", id, "database_directory") || "/var/lib/nlbwmon";
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
let services = bus.call("service", "list", { name: "nlbwmon" });
if (bus.error() || !services.nlbwmon) exit(1);
let all = services.nlbwmon.instances;
if (length(all) !== 1) exit(1);
let instance = all[keys(all)[0]], cmd = instance.command;
if (!instance.running || cmd[0] !== "/usr/sbin/nlbwmon") exit(1);
function checkOption(flag, value) {
    let i = index(cmd, flag);
    if (i < 1 || rindex(cmd, flag) !== i || cmd[i+1] !== value) exit(1);
}
checkOption("-o", dir);
checkOption("-I", interval);
`

// 自动清理仅适用于由卡皮巴拉管理保留周期的目录.
const nlbwRetentionCode = nlbwInstanceCode + `
if (cfg.get("nlbwmon", id, "database_generations") !== "0") exit(1);
checkOption("-G", "0");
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

// 验证、同步和清理均持有原文件及目录的描述符. 结束前通过路径复核身份, 识别并发替换.
type trafficSnapshot struct {
	root                *os.Root
	file                *os.File
	parent, dir, before os.FileInfo
	name, date          string
}

func trustedTrafficDirectory(path string) (os.FileInfo, os.FileInfo, error) {
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() || !trafficOwner(parent) {
		return nil, nil, os.ErrPermission
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !trafficOwner(info) {
		return nil, nil, os.ErrPermission
	}
	return parent, info, nil
}

func openTrafficSnapshot(dir, day string) (*trafficSnapshot, error) {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil || t.Year() < 2000 || t.Year() > 3000 {
		return nil, errResponse
	}
	parent, info, err := trustedTrafficDirectory(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, os.ErrPermission
	}
	date := t.Format("20060102")
	name, before, err := trafficFile(root, date)
	if err != nil {
		root.Close()
		return nil, err
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		root.Close()
		return nil, err
	}
	if opened, err := f.Stat(); err != nil || !os.SameFile(opened, before) {
		f.Close()
		root.Close()
		return nil, errResponse
	}
	return &trafficSnapshot{root: root, file: f, parent: parent, dir: info, before: before, name: name, date: date}, nil
}

func (s *trafficSnapshot) close() {
	s.file.Close()
	s.root.Close()
}

func (s *trafficSnapshot) unchanged(ctx context.Context) error {
	parent, info, err := trustedTrafficDirectory(s.root.Name())
	if err != nil || !os.SameFile(s.parent, parent) || !os.SameFile(s.dir, info) {
		return os.ErrPermission
	}
	current, after, err := trafficFile(s.root, s.date)
	if err != nil || s.name != current || !os.SameFile(s.before, after) || s.before.Size() != after.Size() ||
		!s.before.ModTime().Equal(after.ModTime()) {
		return errResponse
	}
	return ctx.Err()
}

// 只处理受信目录内的固定日期文件. removeIf 为空时仅读取指纹.
func inspectTrafficFile(ctx context.Context, dir, day, removeIf string, rows map[string]Traffic) (string, error) {
	s, err := openTrafficSnapshot(dir, day)
	if err != nil {
		return "", err
	}
	defer s.close()
	fingerprint, err := hashTrafficFile(s.file, s.date, rows)
	if err != nil {
		return "", err
	}
	if err := s.unchanged(ctx); err != nil {
		return "", err
	}
	if removeIf == "" {
		return fingerprint, nil
	}
	if removeIf != fingerprint {
		return "", errResponse
	}
	handle, err := s.root.Open(".")
	if err != nil {
		return "", err
	}
	defer handle.Close()
	if err := s.root.Remove(s.name); err != nil {
		return "", err
	}
	return fingerprint, handle.Sync()
}
