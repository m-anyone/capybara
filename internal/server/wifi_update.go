package server

import (
	"bytes"
	"encoding/json"

	"capybara/internal/openwrt"
)

type wifiUpdate openwrt.WiFiUpdate
type wifiUpdateText string
type wifiUpdateAccess openwrt.WiFiUpdateAccess

// 空字符串在路由器接口中表示保留原值, HTTP 请求只允许通过省略字段表达保留.
func (s *wifiUpdateText) UnmarshalJSON(data []byte) error {
	if err := (*wifiText)(s).UnmarshalJSON(data); err != nil || *s == "" {
		return openwrt.ErrInvalidWiFi
	}
	return nil
}

func (u *wifiUpdate) UnmarshalJSON(data []byte) error {
	var access *wifiUpdateAccess
	if !decodeFields(json.NewDecoder(bytes.NewReader(data)), map[string]any{
		"newSSID":    &optionalField{(*wifiUpdateText)(&u.NewSSID)},
		"password":   &optionalField{(*wifiUpdateText)(&u.Password)},
		"encryption": &optionalField{(*wifiUpdateText)(&u.Encryption)},
		"enabled":    &optionalField{&u.Enabled},
		"radios":     &optionalField{&u.Radios},
		"access":     &optionalField{&access},
	}) {
		return openwrt.ErrInvalidWiFi
	}
	u.Access = (*openwrt.WiFiUpdateAccess)(access)
	if !openwrt.ValidWiFiUpdate(openwrt.WiFiUpdate(*u)) {
		return openwrt.ErrInvalidWiFi
	}
	return nil
}

// 权限变更同时提交完整目标和原始快照, 由路由器核对编辑期间的变化.
func (a *wifiUpdateAccess) UnmarshalJSON(data []byte) error {
	var internet, lan, admin *bool
	var limit *wifiLimit
	if !decodeFields(json.NewDecoder(bytes.NewReader(data)), map[string]any{
		"internet": &internet, "lan": &lan, "admin": &admin,
		"limit":          &optionalField{&limit},
		"expectedAccess": (*wifiAccessSnapshot)(&a.ExpectedAccess),
	}) || internet == nil || lan == nil || admin == nil {
		return openwrt.ErrInvalidWiFi
	}
	a.Internet, a.LAN, a.Admin = *internet, *lan, *admin
	a.Limit = (*openwrt.WiFiLimit)(limit)
	return nil
}
