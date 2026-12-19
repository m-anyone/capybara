package openwrt

import (
	"context"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	LimitHookPath = "/etc/hotplug.d/iface/95-capybara-limits"
	LimitKeepPath = "/lib/upgrade/keep.d/capybara-limits"
	limitKeep     = LimitHookPath + "\n" + LimitKeepPath + "\n"
	limitLock     = "/var/run/capybara-limits.lock"
)

//go:embed limits/rules.uc
var limitBuilder string

//go:embed limits/apply.uc
var limitApply string

// fw4 的 script include 和接口 hotplug 共同加载此文件. 仅使用系统已有命令.
// 子 shell 将锁和脚本的退出状态限制在本次调用内, 保留 hotplug 后续任务.
var limitHook = `#!/bin/sh
# capybara-limits-v1
(
    /usr/bin/ucode - <<'CAPYBARA_LIMITS'
let lockPath = "` + limitLock + `", lockFS = require("fs");
let entry = lockFS.lstat(lockPath);
if (entry && entry.type !== "file") exit(1);
let lock = lockFS.open(lockPath, "a", 384);
if (!lock || !lock.lock("x")) exit(1);
` + limitsCursor + limitDevicesCode + limitBuilder + limitApply + `
CAPYBARA_LIMITS
) || logger -t capybara-limits 'Failed to apply device limits'
`

func ValidLimitAsset(path string, content []byte) bool {
	return path == LimitHookPath && string(content) == limitHook ||
		path == LimitKeepPath && string(content) == limitKeep
}

// 与 fw4 和热插拔共用文件锁, 避免旧的接口事件在保存后覆盖新规则.
func (c *Client) lockLimitEvents(ctx context.Context) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(c.limitRoot, limitLock), os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, ErrLimitUnavailable
	}
	info, statErr := f.Stat()
	if statErr != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, ErrLimitUnavailable
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, ErrLimitUnavailable
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// 在首次配置或旧版迁移时安装系统钩子. 每项文件独占创建, 失败时只清理由本次创建的文件.
func (c *Client) ensureLimitHooks(ctx context.Context) (func(), error) {
	var added []string
	undo := func() {
		for _, name := range added {
			path := filepath.Join(c.limitRoot, name)
			if data, err := os.ReadFile(path); err == nil && ValidLimitAsset(name, data) {
				_ = os.Remove(path)
			}
		}
	}
	for _, asset := range []struct{ name, content string }{{LimitKeepPath, limitKeep}, {LimitHookPath, limitHook}} {
		path := filepath.Join(c.limitRoot, asset.name)
		if err := installManagedFile(path, asset.content); err != nil {
			if errors.Is(err, os.ErrExist) && trustedLimitFile(path, asset.name) {
				continue
			}
			undo()
			return nil, ErrLimitUnavailable
		}
		added = append(added, asset.name)
	}
	var reply struct{ Added bool }
	if err := c.runUCIScript(ctx, limitIncludeCode, false, &reply); err != nil {
		undo()
		return nil, ErrLimitUnavailable
	}
	return func() {
		if reply.Added && c.runUCIScript(context.WithoutCancel(ctx), limitIncludeCode, true, nil) != nil {
			return
		}
		undo()
	}, nil
}

func trustedLimitFile(path, name string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Size() > maxResponse {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && ValidLimitAsset(name, data)
}

func (c *Client) hasLimitHooks() bool {
	for _, name := range []string{LimitKeepPath, LimitHookPath} {
		if !trustedLimitFile(filepath.Join(c.limitRoot, name), name) {
			return false
		}
	}
	return true
}

// 清空最后一条限速时停用入口, 手工修改过的文件交给管理员保留.
func (c *Client) removeLimitHooks(ctx context.Context) error {
	if err := c.runUCIScript(ctx, limitIncludeCode, true, nil); err != nil {
		return ErrLimitUnavailable
	}
	for _, name := range []string{LimitHookPath, LimitKeepPath} {
		path := filepath.Join(c.limitRoot, name)
		if trustedLimitFile(path, name) {
			_ = os.Remove(path)
		}
	}
	return nil
}
