package openwrt

import (
	"context"
	"errors"
	"path/filepath"
)

func (c *Client) syncLimitConfig(pkg string) error {
	return syncUCIConfig(filepath.Join(c.limitRoot, "/etc/config"), pkg)
}

func (c *Client) limitRegistered(ctx context.Context) (bool, error) {
	var found *bool
	if c.runUCIScript(ctx, limitRegisteredCode, nil, &found) != nil || found == nil {
		return false, ErrLimitUnavailable
	}
	return *found, nil
}

// fw4 登记和注销也可能在提交后丢失回执. 只有正式配置已确认且同步完成才允许删除脚本.
func (c *Client) setLimitRegistration(ctx context.Context, enable bool) error {
	err := c.runUCIScript(ctx, limitIncludeCode, !enable, nil)
	found, readErr := c.limitRegistered(context.WithoutCancel(ctx))
	if readErr != nil {
		return ErrLimitPending
	}
	if found != enable {
		if err != nil && enable {
			return ErrLimitUnavailable
		}
		return ErrLimitPending
	}
	if c.syncLimitConfig("firewall") != nil {
		return ErrLimitPending
	}
	return nil
}

// 每个文件独立处理, 断电留下的半套脚本在启动时也能补齐或清理. 保留手工改过的文件.
func (c *Client) clearLimitAssets(names []string) error {
	for _, name := range names {
		content := limitHook
		if name == LimitKeepPath {
			content = limitKeep
		}
		h, err := hookFor(c.limitRoot, name)
		if err != nil || h.remove(content) != nil {
			return ErrLimitPending
		}
	}
	return nil
}

// 先持久化脚本和防火墙入口, 再保存第一条限速. 仅撤销本次安装且确认没有规则引用的部分.
func (c *Client) ensureLimitHooks(ctx context.Context) (func() error, error) {
	registered, err := c.limitRegistered(ctx)
	if err != nil {
		return nil, err
	}
	var added []string
	fail := func(err error) (func() error, error) {
		if !registered && !errors.Is(err, ErrLimitPending) && c.clearLimitAssets(added) != nil {
			return nil, ErrLimitPending
		}
		return nil, err
	}
	for _, asset := range []struct{ name, content string }{{LimitKeepPath, limitKeep}, {LimitHookPath, limitHook}} {
		h, err := hookFor(c.limitRoot, asset.name)
		if err != nil {
			return fail(ErrLimitUnavailable)
		}
		old, err := h.ensure(asset.content)
		switch {
		case errors.Is(err, errManagedSync):
			return fail(ErrLimitPending)
		case err != nil || old != "" && old != h.content(asset.content):
			return fail(ErrLimitUnavailable)
		case old == "":
			added = append(added, asset.name)
		case syncConfigDir(filepath.Dir(h.target)) != nil || h.target != h.entry && syncConfigDir(filepath.Dir(h.entry)) != nil:
			return fail(ErrLimitPending)
		}
	}
	if !registered {
		if err := c.setLimitRegistration(ctx, true); err != nil {
			return fail(err)
		}
	} else if c.syncLimitConfig("firewall") != nil {
		return nil, ErrLimitPending
	}
	return func() error {
		if registered {
			return nil
		}
		if err := c.setLimitRegistration(context.WithoutCancel(ctx), false); err != nil {
			return ErrLimitPending
		}
		return c.clearLimitAssets(added)
	}, nil
}

// 最后一条限速清空后, 分别检查登记和两份文件, 兼容上次只清理了一部分的情况.
func (c *Client) removeLimitHooks(ctx context.Context) error {
	registered, err := c.limitRegistered(ctx)
	if err != nil {
		return ErrLimitPending
	}
	if registered {
		if err := c.setLimitRegistration(ctx, false); err != nil {
			return ErrLimitPending
		}
	} else if c.syncLimitConfig("firewall") != nil {
		// 上次注销可能只写入了页缓存. 重试仍需同步正式配置, 再删除被引用的脚本.
		return ErrLimitPending
	}
	return c.clearLimitAssets([]string{LimitHookPath, LimitKeepPath})
}
