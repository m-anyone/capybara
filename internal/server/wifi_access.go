package server

import (
	"bytes"
	"encoding/json"
	"net/netip"

	"capybara/internal/openwrt"
)

type wifiAccessSnapshot openwrt.WiFiAccessSnapshot
type wifiLimit openwrt.WiFiLimit

// 上传和下载按整个热点一起提交. 双向均为 0 表示取消限速, 省略 limit 则沿用原值.
func (l *wifiLimit) UnmarshalJSON(data []byte) error {
	var upload, download *int
	if !decodeFields(json.NewDecoder(bytes.NewReader(data)), map[string]any{
		"upload": &upload, "download": &download,
	}) || upload == nil || download == nil {
		return openwrt.ErrInvalidWiFi
	}
	l.Upload, l.Download = *upload, *download
	return nil
}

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
