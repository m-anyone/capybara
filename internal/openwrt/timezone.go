package openwrt

import (
	"context"
	"errors"
	"sort"
)

var ErrInvalidTimezone = errors.New("openwrt: invalid timezone")

type Timezones struct {
	Current string   `json:"current"`
	Zones   []string `json:"zones"`
}

type zoneSetting struct {
	Name string `json:"name"`
	Rule string `json:"rule"`
}

type zoneState struct {
	zoneSetting
	Active  bool
	Pending bool
	Zones   map[string]string
}

func (c *Client) Timezones(ctx context.Context) (Timezones, error) {
	state, err := c.readZones(ctx)
	if err != nil {
		return Timezones{}, err
	}
	current := state.Name
	if current == "" {
		// 老版本可能仅保存 POSIX 规则. 对相同偏移的多个地区保留原值.
		current = state.Rule
		if current == "" || current == "GMT0" || current == "UTC0" {
			current = "UTC"
		}
	}
	list := Timezones{Current: current}
	for name := range state.Zones {
		list.Zones = append(list.Zones, name)
	}
	sort.Strings(list.Zones)
	return list, nil
}

func (c *Client) SetTimezone(ctx context.Context, zone string) error {
	unlock, err := lockSystem(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	state, err := c.readZones(ctx)
	if err != nil {
		return err
	}
	// 客户端只选择名称, POSIX 规则及夏令时转换由路由器提供.
	rule, ok := state.Zones[zone]
	if !ok {
		return ErrInvalidTimezone
	}
	next := zoneSetting{Name: zone, Rule: rule}
	if next == state.zoneSetting && state.Active {
		return nil
	}
	// system reload 也会读取 UCI 暂存区. 等其它 system 修改完成后再应用.
	if state.Pending {
		return errUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 浏览器断开后仍需完成应用或回滚, 每个阶段分别限定超时.
	ctx = context.WithoutCancel(ctx)
	if err := c.applyZone(ctx, state.zoneSetting, next); err != nil {
		if next != state.zoneSetting && c.applyZone(ctx, next, state.zoneSetting) != nil {
			return errors.New("openwrt: timezone rollback failed")
		}
		return err
	}
	return nil
}
