package server

import (
	"context"

	"capybara/internal/openwrt"
)

type wifiPatch struct {
	update            *wifiUpdate
	radios            []string
	enabled           *bool
	newSSID, password *wifiText
}

func (p *wifiPatch) addFields(fields map[string]any) {
	fields["update"] = &optionalField{&p.update}
	fields["radios"] = &optionalField{&p.radios}
	fields["enabled"] = &optionalField{&p.enabled}
	fields["newSSID"] = &optionalField{&p.newSSID}
	fields["password"] = &optionalField{&p.password}
}

// 统一编辑由 update 单独承载, 旧版顶层字段仍按单项操作处理.
func (p wifiPatch) apply(ctx context.Context, r router, ref openwrt.WiFiRef) error {
	switch {
	case p.update != nil:
		if p.newSSID != nil || p.password != nil || p.radios != nil || p.enabled != nil {
			return openwrt.ErrInvalidWiFi
		}
		return r.UpdateWiFi(ctx, ref, openwrt.WiFiUpdate(*p.update))
	case p.newSSID != nil || p.password != nil:
		if p.newSSID == nil || p.radios != nil || p.enabled != nil {
			return openwrt.ErrInvalidWiFi
		}
		// 仅省略密码字段时沿用现有密码. 显式提供的新密码按新增规则校验.
		password := ""
		if p.password != nil {
			password = string(*p.password)
			if password == "" {
				return openwrt.ErrInvalidWiFi
			}
		}
		ssid := string(*p.newSSID)
		if !openwrt.ValidWiFiEdit(ssid, password) {
			return openwrt.ErrInvalidWiFi
		}
		return r.EditWiFi(ctx, ref, ssid, password)
	case p.enabled != nil && p.radios == nil:
		return r.SetWiFiEnabled(ctx, ref, *p.enabled)
	case p.enabled == nil && openwrt.ValidWiFiBands(p.radios):
		return r.SetWiFiBands(ctx, ref, p.radios)
	default:
		return openwrt.ErrInvalidWiFi
	}
}
