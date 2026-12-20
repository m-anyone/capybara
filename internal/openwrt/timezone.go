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
	return c.changeTimezone(ctx, "", zone, false)
}

func (c *Client) ReplaceImportTimezone(ctx context.Context, expected, next string, rollback bool) error {
	if expected == "" {
		return ErrInvalidTimezone
	}
	if err := c.changeTimezone(ctx, expected, next, rollback); err != nil {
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

func (c *Client) changeTimezone(ctx context.Context, expected, zone string, rollback bool) error {
	unlock, err := lockTimezone(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	m := cronManager{c, c.timezoneCronPath}
	// 新请求先处理上一次未确认的恢复, 再读取本次修改的起点.
	if err := m.resumeTimezone(ctx); err != nil {
		return err
	}
	state, err := c.readZones(ctx)
	if err != nil {
		return err
	}
	importing := expected != ""
	if importing {
		if state.matchesImportZone(zone) {
			if state.Active {
				// 进程可能在 system reload 之后中断, 补齐 cron 的时区同步.
				return m.applyTimezone(ctx, nil, rollback)
			}
		} else if !state.matchesImportZone(expected) {
			return ErrImportConflict
		}
	}
	rule, ok := state.Zones[zone]
	if !ok {
		return ErrInvalidTimezone
	}
	next := zoneSetting{Name: zone, Rule: rule}
	if next == state.zoneSetting && state.Active {
		return nil
	}
	if state.Pending {
		return errUnavailable
	}
	change := &timezoneChange{Before: state.zoneSetting, After: next, Import: importing}
	return m.applyTimezone(ctx, change, rollback)
}
