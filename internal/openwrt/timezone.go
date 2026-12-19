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

func (state zoneState) current() string {
	current := state.Name
	if current == "" {
		// 老版本可能仅保存 POSIX 规则. 对相同偏移的多个地区保留原值.
		current = state.Rule
		if current == "" || current == "GMT0" || current == "UTC0" {
			current = "UTC"
		}
	}
	return current
}

func (c *Client) Timezones(ctx context.Context) (Timezones, error) {
	state, err := c.readZones(ctx)
	if err != nil {
		return Timezones{}, err
	}
	list := Timezones{Current: state.current()}
	for name := range state.Zones {
		list.Zones = append(list.Zones, name)
	}
	sort.Strings(list.Zones)
	return list, nil
}

func (c *Client) SetTimezone(ctx context.Context, zone string) error {
	return c.setTimezone(ctx, "", zone)
}

func (c *Client) ReplaceImportTimezone(ctx context.Context, expected, next string) error {
	if expected == "" {
		return ErrInvalidTimezone
	}
	if err := c.setTimezone(ctx, expected, next); err != nil {
		return err
	}
	return syncUCIConfig("/etc/config", "system")
}

// 导入只替换可通过路由器时区表还原的配置. 同名地区的自定义 POSIX 规则也属于外部修改.
func (state zoneState) matchesImportZone(zone string) bool {
	if zone == "UTC" && state.current() == "UTC" {
		return state.Rule == "" || state.Rule == "UTC0" || state.Rule == "GMT0"
	}
	rule, ok := state.Zones[zone]
	return ok && state.Name == zone && state.Rule == rule
}

func (c *Client) setTimezone(ctx context.Context, expected, zone string) error {
	unlock, err := lockSystem(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	state, err := c.readZones(ctx)
	if err != nil {
		return err
	}
	if expected != "" {
		if state.matchesImportZone(zone) {
			if state.Active {
				// 在 system reload 和重载 cron 之间中断时, 补齐对定时任务的同步.
				return c.ReloadCronTimezone(ctx)
			}
		} else if !state.matchesImportZone(expected) {
			return ErrImportConflict
		}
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
	// 导入流程按持久化的步骤统一回滚. 恢复中途失败时保留进度供下次继续.
	if expected != "" {
		return c.applyZone(ctx, state.zoneSetting, next, true)
	}
	if err := c.applyZone(ctx, state.zoneSetting, next, false); err != nil {
		if next != state.zoneSetting && c.applyZone(ctx, next, state.zoneSetting, false) != nil {
			return errors.New("openwrt: timezone rollback failed")
		}
		return err
	}
	return nil
}
