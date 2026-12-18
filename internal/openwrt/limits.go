package openwrt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

var (
	ErrInvalidLimit     = errors.New("openwrt: invalid device limit")
	ErrLimitUnavailable = errors.New("openwrt: device limits unavailable")
	limitWrites         = make(chan struct{}, 1)
)

// 上下行单位均为 Kbps. 单方向为零表示该方向不限速.
type DeviceLimit struct {
	MAC      string `json:"mac"`
	Upload   int    `json:"upload"`
	Download int    `json:"download"`
}

type LimitConfig struct {
	Limits     []DeviceLimit `json:"limits"`
	Offloading bool          `json:"offloading"`
	Active     bool          `json:"active"`
}

func ValidDeviceLimit(limit DeviceLimit) bool {
	const max = 10_000_000
	return limit.MAC != "" && DeviceMAC(limit.MAC) == limit.MAC &&
		limit.Upload >= 0 && limit.Upload <= max && limit.Download >= 0 && limit.Download <= max
}

func lockLimits(ctx context.Context) error {
	select {
	case limitWrites <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) DeviceLimits(ctx context.Context) (LimitConfig, error) {
	if err := lockLimits(ctx); err != nil {
		return LimitConfig{}, err
	}
	defer func() { <-limitWrites }()
	rows, err := c.readLimits(ctx)
	if err != nil {
		return LimitConfig{}, err
	}
	net, err := c.limitNetwork(ctx)
	result := LimitConfig{Limits: rows, Offloading: net.Offloading, Active: len(rows) == 0}
	if flow, err := c.limitNFT(ctx, "", "list", "flowtables"); err == nil && strings.Contains(flow, "flowtable ") {
		result.Offloading = true
	}
	if len(rows) > 0 && err == nil {
		table, err := c.currentLimitTable(ctx)
		rules, buildErr := makeLimitRules(rows, net.Devices)
		result.Active = err == nil && buildErr == nil && rules.active(table)
	}
	return result, nil
}

func (c *Client) SetDeviceLimit(ctx context.Context, limit DeviceLimit) error {
	if !ValidDeviceLimit(limit) {
		return ErrInvalidLimit
	}
	return c.syncLimits(ctx, &limit)
}

func (c *Client) RefreshDeviceLimits(ctx context.Context) error {
	return c.syncLimits(ctx, nil)
}

// 刷新与手工修改共用锁. 启动时清理已删除配置对应的旧表, 空配置后续仅读 UCI.
func (c *Client) syncLimits(ctx context.Context, edit *DeviceLimit) error {
	if err := lockLimits(ctx); err != nil {
		return err
	}
	defer func() { <-limitWrites }()
	prev, err := c.readLimits(ctx)
	if err != nil {
		return err
	}
	next := prev
	if edit != nil {
		next = make([]DeviceLimit, 0, len(prev)+1)
		for _, row := range prev {
			if row.MAC != edit.MAC {
				next = append(next, row)
			}
		}
		if edit.Upload > 0 || edit.Download > 0 {
			next = append(next, *edit)
		}
		if len(next) > MaxDeviceLimits {
			return ErrInvalidLimit
		}
		slices.SortFunc(next, func(a, b DeviceLimit) int { return strings.Compare(a.MAC, b.MAC) })
	}
	if len(prev) == 0 && len(next) == 0 && c.limitsCleared {
		return nil
	}
	c.limitsCleared = false
	var net limitNetwork
	if len(next) > 0 {
		net, err = c.limitNetwork(ctx)
		if err != nil {
			return err
		}
	}
	rules, err := makeLimitRules(next, net.Devices)
	if err != nil {
		return err
	}
	table, err := c.currentLimitTable(ctx)
	if err != nil {
		return err
	}
	apply := !rules.active(table)
	if apply {
		if _, err := c.limitNFT(ctx, rules.script, "--check", "-f", "-"); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 预检成功后才写入 UCI. nft 以单个原子事务提交整张独立表.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	changed := !slices.Equal(prev, next)
	if changed {
		if err := c.writeLimits(ctx, prev, next); err != nil {
			return err
		}
	}
	if apply && !c.loadLimitRules(ctx, rules) {
		if changed && c.writeLimits(ctx, next, prev) == nil {
			c.restoreLimitRules(ctx, prev, net.Devices)
		}
		return ErrLimitUnavailable
	}
	c.limitsCleared = len(next) == 0
	return nil
}

// nft 事务被拒时旧表通常仍在. 核验失败时只对仍受管的表进行回滚.
func (c *Client) restoreLimitRules(ctx context.Context, prev []DeviceLimit, devices []string) {
	table, err := c.currentLimitTable(ctx)
	if err != nil {
		return
	}
	if len(prev) > 0 && len(devices) == 0 {
		net, err := c.limitNetwork(ctx)
		if err != nil {
			return
		}
		devices = net.Devices
	}
	old, err := makeLimitRules(prev, devices)
	if err == nil && !old.active(table) {
		if _, err := c.limitNFT(ctx, old.script, "--check", "-f", "-"); err == nil {
			c.loadLimitRules(ctx, old)
		}
	}
}
