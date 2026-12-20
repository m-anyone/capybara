package openwrt

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"
)

// 编辑和回滚共用同一套确认逻辑. 命令超时也可能已经写入, 用独立的读取期限判断实际结果.
func (c *Client) persistLimits(ctx context.Context, before, after []DeviceLimit) error {
	changed := !slices.Equal(before, after)
	var writeErr error
	if changed {
		writeErr = c.writeLimits(ctx, before, after)
		ctx = context.WithoutCancel(ctx)
	}
	actual, err := c.readLimits(ctx)
	if err != nil {
		return ErrLimitPending
	}
	if !slices.Equal(actual, after) {
		if writeErr != nil && slices.Equal(actual, before) {
			return writeErr
		}
		// 出现另一份配置时留给下一轮按最新 UCI 核对.
		return ErrLimitPending
	}
	if len(actual) == 0 {
		if _, err := c.stat(LimitConfigPath); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	if c.syncLimitConfig("capybara") != nil {
		return ErrLimitPending
	}
	return nil
}

func (c *Client) commitLimits(ctx context.Context, prev, next []DeviceLimit, rules limitRules, apply, edit bool) error {
	var undo func() error
	if edit && len(next) > 0 {
		var err error
		undo, err = c.ensureLimitHooks(ctx)
		if err != nil {
			return err
		}
	}
	if err := c.persistLimits(ctx, prev, next); err != nil {
		if !errors.Is(err, ErrLimitPending) && len(prev) == 0 && undo != nil && undo() != nil {
			return ErrLimitPending
		}
		return err
	}
	if apply {
		if err := c.loadLimitRules(ctx, rules); err != nil {
			// 仅确认内核没有应用新规则后才回滚. 状态未知时保留生效入口, 后台按正式配置重试.
			if errors.Is(err, ErrLimitPending) || slices.Equal(prev, next) {
				return ErrLimitPending
			}
			return c.rollbackLimits(ctx, prev, next, undo)
		}
	}
	return c.finishLimits(ctx, next)
}

func (c *Client) finishLimits(ctx context.Context, expected []DeviceLimit) error {
	// 删除最后一条限速时, 必须确认配置仍为空且内核已经清空, 最后才撤销系统入口.
	rows, err := c.readLimits(ctx)
	if err != nil || !slices.Equal(rows, expected) {
		return ErrLimitPending
	}
	if len(rows) == 0 {
		if err := c.removeLimitHooks(ctx); err != nil {
			return ErrLimitPending
		}
		c.limitsCleared = true
	} else if registered, err := c.limitRegistered(ctx); err != nil || !registered || !c.hasLimitHooks() {
		return ErrLimitPending
	}
	return nil
}

// 只有 UCI 仍然匹配本次提交时才能回滚. 旧表也要按当前接口重新生成并复核.
func (c *Client) rollbackLimits(ctx context.Context, prev, next []DeviceLimit, undo func() error) error {
	rescue, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if c.persistLimits(rescue, next, prev) != nil {
		return ErrLimitPending
	}
	rules, apply, err := c.planLimitRules(rescue, prev)
	if err != nil || apply && c.loadLimitRules(rescue, rules) != nil {
		return ErrLimitPending
	}
	if len(prev) == 0 && undo != nil {
		if rows, err := c.readLimits(rescue); err != nil || len(rows) != 0 || undo() != nil {
			return ErrLimitPending
		}
	} else if c.finishLimits(rescue, prev) != nil {
		return ErrLimitPending
	}
	return ErrLimitUnavailable
}
