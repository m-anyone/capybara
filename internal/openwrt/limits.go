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
		rules, buildErr := c.makeLimitRules(ctx, rows, net.Devices)
		result.Active = err == nil && buildErr == nil && rules.active(table) && net.Registered && c.hasLimitHooks()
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

// 启动时迁移已有规则, 日常恢复由 OpenWrt 的接口事件和 fw4 驱动.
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
	// 与 WiFi 写入串行修改 firewall. 必须先拿 WiFi 锁, 让正在重载的 fw4 可以完成系统事件.
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	c.limitsCleared = false
	lock, err := c.lockLimitEvents(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	// 迁移时网桥可能尚未就绪, 先接管系统事件以便接口上线后应用.
	if edit == nil && len(next) > 0 {
		if _, err := c.ensureLimitHooks(ctx); err != nil {
			return err
		}
	}
	var net limitNetwork
	if len(next) > 0 {
		net, err = c.limitNetwork(ctx)
		if err != nil {
			return err
		}
	}
	rules, err := c.makeLimitRules(ctx, next, net.Devices)
	if err != nil {
		return err
	}
	table, err := c.currentLimitTable(ctx)
	if err != nil {
		return err
	}
	apply := !rules.active(table)
	if apply {
		if _, err := c.limitNFT(ctx, rules.Script, "--check", "-f", "-"); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 预检成功后才写入 UCI. nft 以单个原子事务提交整张独立表.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	var undo func()
	if edit != nil && len(next) > 0 {
		undo, err = c.ensureLimitHooks(ctx)
		if err != nil {
			return err
		}
	}
	changed := !slices.Equal(prev, next)
	if changed {
		if err := c.writeLimits(ctx, prev, next); err != nil {
			if undo != nil {
				undo()
			}
			return err
		}
	}
	if apply && !c.loadLimitRules(ctx, rules) {
		if changed && c.writeLimits(ctx, next, prev) == nil {
			c.restoreLimitRules(ctx, prev, net.Devices)
			if undo != nil && len(prev) == 0 {
				undo()
			}
		}
		return ErrLimitUnavailable
	}
	if len(next) == 0 && c.hasLimitHooks() {
		if err := c.removeLimitHooks(ctx); err != nil {
			if changed && c.writeLimits(ctx, next, prev) == nil {
				c.restoreLimitRules(ctx, prev, net.Devices)
			}
			return err
		}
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
	old, err := c.makeLimitRules(ctx, prev, devices)
	if err == nil && !old.active(table) {
		if _, err := c.limitNFT(ctx, old.Script, "--check", "-f", "-"); err == nil {
			c.loadLimitRules(ctx, old)
		}
	}
}
