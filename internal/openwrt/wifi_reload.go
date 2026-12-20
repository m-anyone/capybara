package openwrt

import (
	"context"
	"slices"

	"capybara/internal/diagnostics"
)

// 空 Section 表示网卡参数变更. 热点切换频段时, 同时核对移出和新加入的网卡.
type wifiReloadScope struct {
	Section string   `json:"section,omitempty"`
	Radios  []string `json:"radios"`
}

func (s wifiReloadScope) name() string {
	// 同一热点即使下一次选择的频段不同, 也要先核对之前的操作.
	if s.Section != "" {
		return "reload-" + Revision([]string{"iface", s.Section})
	}
	return "reload-" + Revision([]string{"radio", s.Radios[0]})
}

func (s wifiReloadScope) valid() bool {
	// 有效记录始终小于读取时的 1 KiB 上限.
	if s.Section == "" && len(s.Radios) != 1 ||
		s.Section != "" && (len(s.Section) > 128 || !wifiSection.MatchString(s.Section)) ||
		len(s.Radios) == 0 || len(s.Radios) > 4 {
		return false
	}
	for i, id := range s.Radios {
		if len(id) > 128 || !wifiSection.MatchString(id) || i > 0 && id <= s.Radios[i-1] {
			return false
		}
	}
	return true
}

func (change wifiChange) reloadJournal() *wifiJournal {
	var scope wifiReloadScope
	if change.Radio != nil {
		scope.Radios = []string{change.Radio.ID}
	} else {
		var ref WiFiRef
		switch {
		case change.Edit != nil:
			ref = change.Edit.WiFiRef
		case change.Power != nil:
			ref = change.Power.WiFiRef
		case change.Bands != nil:
			ref = *change.Bands
		case change.Delete != nil:
			ref = *change.Delete
		case change.Toggle != nil:
			ref = *change.Toggle
		}
		scope.Section = ref.ID
		ids := []string{ref.Radio}
		if ref.Secondary != "" {
			ids = append(ids, ref.Secondary)
		}
		ids = append(ids, change.Radios...)
		slices.Sort(ids)
		scope.Radios = slices.Compact(ids)
	}
	return &wifiJournal{Action: "reload", Name: scope.name(), Reload: &scope}
}

// 以已提交的 wireless 为准, 包括管理员后续的编辑. 每轮至多重载一次,
// 频段启动或 DFS 期间只观察进度, 确认已生效的范围各自清理.
func (c *Client) recoverWiFiReloads(ctx context.Context, jobs []wifiJournal, canReload bool) WiFiRecovery {
	if c.syncWiFiConfig("wireless") != nil {
		diagnostics.Warn(ctx, "wifi.recover", "retry", diagnostics.Reason("wifi_storage"))
		return WiFiRetry
	}
	state := WiFiRecovered
	for _, j := range jobs {
		if ctx.Err() != nil {
			return WiFiRetry
		}
		var status string
		check := func() error {
			return c.runUCIScript(ctx, wifiReloadStatusCode, j.Reload, &status)
		}
		err := check()
		if err == nil && status == "stale" && canReload {
			canReload = false
			if c.reloadWiFi(ctx) != nil {
				state = WiFiRetry
				continue
			}
			err = check()
		}
		if err != nil || status != "ready" {
			state = WiFiRetry
			continue
		}
		diagnostics.Info(ctx, "wifi.recover", "recovered")
		state = max(state, c.finishWiFiJournal(ctx, &j))
	}
	return state
}
