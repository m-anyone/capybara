package openwrt

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"time"
)

const dnsmasqService = "/etc/init.d/dnsmasq"

// UCI 提交和返回 ok 是两个步骤. 命令超时或响应损坏时, 在同一写锁内用新的时限核对落盘结果.
// 正向写入和回滚共用此逻辑, 每次只提交一次.
func (c *Client) commitHosts(ctx context.Context, before, want []Host) error {
	err := c.writeHosts(ctx, before, want)
	if !errors.Is(err, errUnavailable) && !errors.Is(err, errResponse) {
		return err
	}
	start := time.Now()
	current, readErr := c.readHosts(ctx, hostsCheckedReadCode)
	switch {
	case readErr != nil:
		err = readErr
	case slices.Equal(current, want):
		err = nil
	case !slices.Equal(current, before):
		err = ErrHostsChanged
	}
	logStep(ctx, "hosts.confirm", start, err)
	return err
}

func (c *Client) applyHosts(ctx context.Context, before, want []Host) error {
	if err := c.commitHosts(ctx, before, want); err != nil {
		return err
	}
	err := c.reloadHosts(ctx, want)
	if err == nil || errors.Is(err, ErrHostsChanged) || errors.Is(err, ErrHostsPending) {
		return err
	}

	// 只有当前记录仍等于本次目标时, UCI 脚本才允许回滚. 发生并发编辑时由页面处理冲突.
	start := time.Now()
	undoErr := c.commitHosts(ctx, want, before)
	if undoErr == nil {
		undoErr = c.reloadHosts(ctx, before)
	}
	logStep(ctx, "hosts.rollback", start, undoErr)
	if errors.Is(undoErr, ErrHostsChanged) || errors.Is(undoErr, ErrHostsPending) {
		return undoErr
	}
	if undoErr != nil {
		return errors.New("openwrt: hosts rollback failed")
	}
	return err
}

func (c *Client) reloadHosts(ctx context.Context, want []Host) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	start := time.Now()
	err := c.reloadDNSMasq(ctx)
	if err != nil {
		logStep(ctx, "hosts.reload", start, err)
		return errUnavailable
	}
	current, err := c.readHosts(ctx, hostsCheckedReadCode)
	if err == nil && !slices.Equal(current, want) {
		err = ErrHostsChanged
	}
	logStep(ctx, "hosts.reload", start, err)
	return err
}

func (c *Client) reloadDNSMasq(ctx context.Context) error {
	if err := c.run(exec.CommandContext(ctx, dnsmasqService, "reload")); err != nil {
		return err
	}
	return c.waitDNSMasq(ctx)
}

// procd 异步启动服务. running 返回 1 时短暂等待, 与重载和配置回读共享总时限.
func (c *Client) waitDNSMasq(ctx context.Context) error {
	for {
		err := c.run(exec.CommandContext(ctx, dnsmasqService, "running"))
		var status interface{ ExitCode() int }
		if !errors.As(err, &status) || status.ExitCode() != 1 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
