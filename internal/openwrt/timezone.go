package openwrt

import (
	"context"
	"errors"
	"sort"
)

var (
	ErrInvalidTimezone = errors.New("openwrt: invalid timezone")
	ErrTimezoneChanged = errors.New("openwrt: timezone changed")
)

type Timezones struct {
	Current  string   `json:"current"`
	Revision string   `json:"revision"`
	Zones    []string `json:"zones"`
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
	// 使用原始地区名和 POSIX 规则. 显示名称相同的自定义规则也有独立版本.
	list := Timezones{Current: state.current(), Revision: Revision(state.zoneSetting)}
	for name := range state.Zones {
		list.Zones = append(list.Zones, name)
	}
	sort.Strings(list.Zones)
	return list, nil
}

func (c *Client) SetTimezone(ctx context.Context, revision, zone string) error {
	if !ValidRevision(revision) || zone == "" {
		return ErrInvalidTimezone
	}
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
	rule, ok := state.Zones[zone]
	if !ok {
		return ErrInvalidTimezone
	}
	next := zoneSetting{Name: zone, Rule: rule}
	if next == state.zoneSetting && state.Active {
		return nil
	}
	// 已生效的重复保存直接确认. 写入前用锁内快照核对旧页面.
	if revision != Revision(state.zoneSetting) {
		return ErrTimezoneChanged
	}
	if state.Pending {
		return errUnavailable
	}
	change := &timezoneChange{Before: state.zoneSetting, After: next}
	return m.applyTimezone(ctx, change)
}
