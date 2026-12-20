package openwrt

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidHostname     = errors.New("openwrt: invalid hostname")
	ErrHostnameChanged     = errors.New("openwrt: hostname changed")
	ErrHostnamePending     = errors.New("openwrt: pending system changes")
	ErrHostnameUnconfirmed = errors.New("openwrt: hostname save unconfirmed")
	hostnamePattern        = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
)

func ValidHostname(name string) bool {
	return hostnamePattern.MatchString(name)
}

type HostnameState struct {
	Hostname   string `json:"hostname"`
	Configured string `json:"configured"`
}

// ConfiguredName 与 OpenWrt 启动时加载的名称一致, UCI 省略 hostname 时使用系统默认值.
func (s HostnameState) ConfiguredName() string {
	return cmp.Or(s.Configured, "OpenWrt")
}

// 已有名称可能来自 SSH 或 LuCI. 快照保留原值, 只有新名称要求符合单个主机名标签的规则.
func (s HostnameState) Valid() bool {
	return s.Hostname != "" && len(s.Hostname) <= 64 && len(s.Configured) <= 253 &&
		utf8.ValidString(s.Hostname) && utf8.ValidString(s.Configured) &&
		strings.IndexFunc(s.Hostname, unicode.IsControl) < 0 && strings.IndexFunc(s.Configured, unicode.IsControl) < 0
}

func (c *Client) Hostname(ctx context.Context) (HostnameState, error) {
	unlock, err := lockSystem(ctx)
	if err != nil {
		return HostnameState{}, err
	}
	defer unlock()
	return c.readHostname(ctx, false)
}

func (c *Client) SetHostname(ctx context.Context, expected HostnameState, name string) error {
	if !ValidHostname(name) || !expected.Valid() {
		return ErrInvalidHostname
	}
	// 限制与时区写入共用的锁等待时间. 开始提交后使用独立时限完成核对与回滚.
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	unlock, err := lockSystem(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := c.readHostname(ctx, true)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// 重试时可以从已提交 UCI 的步骤继续, 两处均已更新时直接确认.
	saved := HostnameState{Hostname: expected.Hostname, Configured: name}
	target := HostnameState{Hostname: name, Configured: name}
	if current == target {
		return nil
	}
	if current != expected && current != saved {
		return ErrHostnameChanged
	}
	ctx = context.WithoutCancel(ctx)
	wroteConfig := current != saved
	if wroteConfig {
		current, err = c.changeHostname(ctx, expected, saved)
		if err != nil || current == target {
			return err
		}
		if current == expected {
			return errUnavailable
		}
		if current != saved {
			return ErrHostnameChanged
		}
	}

	current, err = c.changeHostname(ctx, saved, target)
	if err != nil || current == target {
		return err
	}
	if current != saved {
		return ErrHostnameChanged
	}
	// 仅在确认内核仍为旧值时撤销本次写入. 回滚也检查运行值和持久值.
	if wroteConfig {
		start := time.Now()
		err = c.rollbackHostname(ctx, saved, expected)
		logStep(ctx, "system.rollback_hostname", start, err)
		if err != nil {
			return err
		}
	}
	return errUnavailable
}

func (c *Client) rollbackHostname(ctx context.Context, saved, original HostnameState) error {
	current, err := c.changeHostname(ctx, saved, original)
	if err != nil || current == original {
		return err
	}
	if current == saved {
		return ErrHostnameUnconfirmed
	}
	return ErrHostnameChanged
}
