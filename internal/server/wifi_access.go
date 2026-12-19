package server

import (
	"bytes"
	"encoding/json"
	"net/netip"

	"capybara/internal/openwrt"
)

type wifiAccessSnapshot openwrt.WiFiAccessSnapshot

// 老客户端可省略快照. 提供快照时逐字段校验, 区分缺失权限和已关闭的权限.
func (s *wifiAccessSnapshot) UnmarshalJSON(data []byte) error {
	var internet, lan, admin *bool
	var gateway *string
	if !decodeFields(json.NewDecoder(bytes.NewReader(data)), map[string]any{
		"gateway": &gateway, "internet": &internet, "lan": &lan, "admin": &admin,
	}) || gateway == nil || internet == nil || lan == nil || admin == nil {
		return openwrt.ErrInvalidWiFi
	}
	if *gateway != "" {
		ip, err := netip.ParseAddr(*gateway)
		if err != nil || !ip.Is4() {
			return openwrt.ErrInvalidWiFi
		}
	}
	*s = wifiAccessSnapshot{Gateway: *gateway, Internet: *internet, LAN: *lan, Admin: *admin}
	return nil
}
