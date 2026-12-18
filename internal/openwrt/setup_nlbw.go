package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

var (
	ErrNLBWStopped    = errors.New("openwrt: nlbwmon is not running")
	ErrPackageInstall = errors.New("openwrt: failed to install nlbwmon")
	ErrTrafficConfig  = errors.New("openwrt: failed to configure nlbwmon")
	ErrTrafficStart   = errors.New("openwrt: failed to start nlbwmon")
	trafficWrites     = make(chan struct{}, 1)
)

const nlbwService = "/etc/init.d/nlbwmon"

func (c *Client) nlbwExecutable(path string) error {
	file, err := c.stat(path)
	if err != nil {
		return err
	}
	if !file.Mode().IsRegular() || file.Mode().Perm()&0111 == 0 {
		return errUnavailable
	}
	return nil
}

// SetupTraffic 由已授权的安装任务调用. 串行检查实际状态, 重试时只执行仍需完成的步骤.
func (c *Client) SetupTraffic(ctx context.Context) error {
	select {
	case trafficWrites <- struct{}{}:
		defer func() { <-trafficWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	err := c.nlbwExecutable(nlbwPath)
	fresh := errors.Is(err, os.ErrNotExist)
	if fresh {
		if !c.installNLBW(ctx) {
			return ErrPackageInstall
		}
	} else if err != nil {
		return ErrPackageInstall
	}
	if c.nlbwExecutable(nlbwService) != nil || c.nlbwExecutable("/usr/sbin/nlbwmon") != nil {
		return ErrPackageInstall
	}
	return c.enableNLBW(ctx, fresh)
}

// 使用系统已配置的签名软件源和包管理器. apk 按需下载索引, 失败后尝试更新再安装.
func (c *Client) installNLBW(ctx context.Context) bool {
	run := func(path string, args ...string) bool {
		return ctx.Err() == nil && c.run(exec.CommandContext(ctx, path, args...)) == nil
	}
	const apk, opkg = "/usr/bin/apk", "/bin/opkg"
	switch {
	case c.nlbwExecutable(apk) == nil:
		if !run(apk, "add", "nlbwmon") {
			if !run(apk, "update") || !run(apk, "add", "nlbwmon") {
				return false
			}
		}
	case c.nlbwExecutable(opkg) == nil:
		if !run(opkg, "update") || !run(opkg, "install", "nlbwmon") {
			return false
		}
	default:
		return false
	}
	return c.nlbwExecutable(nlbwPath) == nil
}
