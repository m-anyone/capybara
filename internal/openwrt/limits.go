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
	ErrLimitChanged     = errors.New("openwrt: device limit changed")
	ErrLimitUnavailable = errors.New("openwrt: device limits unavailable")
	ErrLimitPending     = errors.New("openwrt: device limits pending recovery")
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
	result := LimitConfig{Limits: rows, Offloading: net.Offloading}
	if flow, err := c.limitNFT(ctx, "", "list", "flowtables"); err == nil && strings.Contains(flow, "flowtable ") {
		result.Offloading = true
	}
	if len(rows) == 0 {
		// 取消后内核可能仍保留旧表, 以实际读回结果为准.
		table, readErr := c.currentLimitTable(ctx)
		result.Active = readErr == nil && table == ""
		if !result.Active {
			c.limitsCleared = false
		}
	} else if err == nil {
		table, err := c.currentLimitTable(ctx)
		rules, buildErr := c.makeLimitRules(ctx, rows, net.Devices)
		result.Active = err == nil && buildErr == nil && rules.active(table) && net.Registered && c.hasLimitHooks()
	}
	return result, nil
}

type limitEdit struct {
	expected DeviceLimit
	target   DeviceLimit
}

func (c *Client) SetDeviceLimit(ctx context.Context, expected, target DeviceLimit) error {
	if !ValidDeviceLimit(expected) || !ValidDeviceLimit(target) || expected.MAC != target.MAC {
		return ErrInvalidLimit
	}
	return c.syncLimits(ctx, &limitEdit{expected: expected, target: target})
}

// 持锁读取 UCI 后只核对当前 MAC. 原规则为空时用该设备的双向零速率表示.
// 其他设备保留最新规则. 目标设备的冲突在生成和应用规则之前返回.
func (edit limitEdit) replace(rows []DeviceLimit) ([]DeviceLimit, error) {
	current := DeviceLimit{MAC: edit.target.MAC}
	next := make([]DeviceLimit, 0, len(rows)+1)
	for _, row := range rows {
		if row.MAC == current.MAC {
			current = row
		} else {
			next = append(next, row)
		}
	}
	if current != edit.expected {
		return nil, ErrLimitChanged
	}
	if edit.target.Upload > 0 || edit.target.Download > 0 {
		next = append(next, edit.target)
	}
	if len(next) > MaxDeviceLimits {
		return nil, ErrInvalidLimit
	}
	slices.SortFunc(next, func(a, b DeviceLimit) int { return strings.Compare(a.MAC, b.MAC) })
	return next, nil
}

func (c *Client) RefreshDeviceLimits(ctx context.Context) error {
	return c.syncLimits(ctx, nil)
}

// 启动时迁移已有规则, 日常恢复由 OpenWrt 的接口事件和 fw4 驱动.
func (c *Client) syncLimits(ctx context.Context, edit *limitEdit) error {
	if err := lockLimits(ctx); err != nil {
		return err
	}
	defer func() { <-limitWrites }()

	// 先拿 WiFi 写锁再锁定系统事件, 让正在重载的 fw4 可以完成已有事件.
	if edit == nil {
		select {
		case wifiWrites <- struct{}{}:
		default:
			return ErrLimitPending
		}
	} else {
		select {
		case wifiWrites <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer func() { <-wifiWrites }()
	lock, err := c.lockLimitEvents(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	// 拿到两把锁之后再取正式配置. 后台恢复始终使用此刻的 UCI, 避免重放早先的编辑.
	prev, err := c.readLimits(ctx)
	if err != nil {
		return err
	}
	next := prev
	if edit != nil {
		next, err = edit.replace(prev)
		if err != nil {
			return err
		}
	}
	if edit == nil && len(prev) == 0 && c.limitsCleared {
		return nil
	}

	c.limitsCleared = false
	// 网桥未就绪时也要先保证 fw4 和 hotplug 能独立加载已保存的规则.
	if edit == nil && len(next) > 0 {
		if _, err := c.ensureLimitHooks(ctx); err != nil {
			return err
		}
	}
	rules, apply, err := c.planLimitRules(ctx, next)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if edit != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		defer cancel()
	}
	return c.commitLimits(ctx, prev, next, rules, apply, edit != nil)
}
