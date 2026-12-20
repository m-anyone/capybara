package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"

	"capybara/internal/diagnostics"
)

var (
	ErrNLBWStopped         = errors.New("openwrt: nlbwmon is not running")
	ErrPackageInstall      = errors.New("openwrt: failed to install nlbwmon")
	ErrTrafficConfig       = errors.New("openwrt: failed to configure nlbwmon")
	ErrTrafficStart        = errors.New("openwrt: failed to start nlbwmon")
	ErrTrafficSetupChanged = errors.New("openwrt: traffic setup state changed")
	trafficWrites          = make(chan struct{}, 1)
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

func ValidTrafficSetupExpectation(expected string) bool {
	return expected == "missing" || expected == "monthly" || expected == "stopped" || expected == "mismatch"
}

// SetupTraffic 在串行锁内复核用户点击时的状态, 安装软件包需要明确的安装操作.
func (c *Client) SetupTraffic(ctx context.Context, expected string) error {
	if !ValidTrafficSetupExpectation(expected) {
		return ErrTrafficSetupChanged
	}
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
	start := time.Now()
	err := c.nlbwExecutable(nlbwPath)
	fresh := errors.Is(err, os.ErrNotExist)
	if fresh {
		if expected != "missing" {
			return ErrTrafficSetupChanged
		}
		err = c.installNLBW(ctx)
	}
	// 软件包安装成功后还要检查启动脚本与守护程序是否就绪.
	if err == nil {
		err = c.nlbwExecutable(nlbwService)
	}
	if err == nil {
		err = c.nlbwExecutable("/usr/sbin/nlbwmon")
	}
	if fresh || err != nil {
		logStep(ctx, "traffic.install", start, err)
	}
	if err != nil {
		return ErrPackageInstall
	}
	return c.enableNLBW(ctx, fresh, expected)
}

// 使用系统已配置的签名软件源和包管理器. apk 按需下载索引, 失败后尝试更新再安装.
func (c *Client) installNLBW(ctx context.Context) error {
	run := func(path string, args ...string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return c.run(exec.CommandContext(ctx, path, args...))
	}
	update := func(path string) error {
		start := time.Now()
		err := run(path, "update")
		logStep(ctx, "traffic.update", start, err)
		return err
	}
	const apk, opkg = "/usr/bin/apk", "/bin/opkg"
	switch {
	case c.nlbwExecutable(apk) == nil:
		start := time.Now()
		if err := run(apk, "add", "nlbwmon"); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			diagnostics.Warn(ctx, "traffic.install", "retry", diagnostics.Elapsed(start),
				diagnostics.Reason(stepReason(ctx, err)), diagnostics.ExitCode(err))
			if err := update(apk); err != nil {
				return err
			}
			if err := run(apk, "add", "nlbwmon"); err != nil {
				return err
			}
		}
	case c.nlbwExecutable(opkg) == nil:
		if err := update(opkg); err != nil {
			return err
		}
		if err := run(opkg, "install", "nlbwmon"); err != nil {
			return err
		}
	default:
		return errUnavailable
	}
	return c.nlbwExecutable(nlbwPath)
}
