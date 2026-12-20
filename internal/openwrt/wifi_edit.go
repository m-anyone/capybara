package openwrt

import (
	"context"
	"net/netip"
)

type wifiEdit struct {
	WiFiRef
	NewSSID    string `json:"newSSID,omitempty"`
	Password   string `json:"password,omitempty"`
	Encryption string `json:"encryption,omitempty"`
}

// WiFiUpdate 只携带用户修改的字段. 空字符串和 nil 表示沿用路由器当前配置.
type WiFiUpdate struct {
	NewSSID    string
	Password   string
	Encryption string
	Enabled    *bool
	Radios     []string
	Access     *WiFiUpdateAccess
}

type WiFiUpdateAccess struct {
	Internet, LAN, Admin bool
	Limit                *WiFiLimit
	ExpectedAccess       WiFiAccessSnapshot
}

func ValidWiFiUpdate(update WiFiUpdate) bool {
	if update.NewSSID != "" && !validSSID(update.NewSSID) ||
		update.Password != "" && !validWiFiPassword(update.Password) ||
		update.Encryption != "" && !validWiFiEncryption(update.Encryption) ||
		update.Access != nil && update.Access.Limit != nil && !ValidWiFiLimit(*update.Access.Limit) ||
		update.Radios != nil && !ValidWiFiBands(update.Radios) {
		return false
	}
	if update.Access != nil && update.Access.ExpectedAccess.Gateway != "" {
		ip, err := netip.ParseAddr(update.Access.ExpectedAccess.Gateway)
		return err == nil && ip.Is4()
	}
	return update.NewSSID != "" || update.Password != "" || update.Encryption != "" ||
		update.Radios != nil || update.Enabled != nil || update.Access != nil
}

// 每项变更都指向同一个原始热点. 在同一个写锁内预检网段, 提交所有频段并重载一次.
func (c *Client) UpdateWiFi(ctx context.Context, ref WiFiRef, update WiFiUpdate) error {
	if !ValidWiFiRef(ref) || !ValidWiFiUpdate(update) {
		return ErrInvalidWiFi
	}
	var change wifiChange
	if update.NewSSID != "" || update.Password != "" || update.Encryption != "" {
		change.Edit = &wifiEdit{WiFiRef: ref, NewSSID: update.NewSSID, Password: update.Password, Encryption: update.Encryption}
	}
	if update.Enabled != nil {
		change.Power = &wifiPower{WiFiRef: ref, Enabled: *update.Enabled}
	}
	if update.Radios != nil {
		change.Bands, change.Radios = &ref, update.Radios
	}
	if a := update.Access; a != nil {
		change.Toggle, change.expectedAccess = &ref, &a.ExpectedAccess
		change.Internet, change.LAN, change.Admin = a.Internet, &a.LAN, &a.Admin
		change.Limit = a.Limit
	}
	return c.changeWiFi(ctx, change)
}

// 旧版单独修改凭据的请求始终提供名称.
func ValidWiFiEdit(newSSID, password string) bool {
	return newSSID != "" && ValidWiFiUpdate(WiFiUpdate{NewSSID: newSSID, Password: password})
}

func (c *Client) EditWiFi(ctx context.Context, ref WiFiRef, newSSID, password string) error {
	if newSSID == "" {
		return ErrInvalidWiFi
	}
	return c.UpdateWiFi(ctx, ref, WiFiUpdate{NewSSID: newSSID, Password: password})
}
