package openwrt

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidWiFi     = errors.New("openwrt: invalid WiFi configuration")
	ErrWiFiConflict    = errors.New("openwrt: WiFi configuration conflict")
	ErrWiFiSharedLAN   = errors.New("openwrt: wireless AP on wired LAN")
	ErrWiFiRollback    = errors.New("openwrt: WiFi rollback failed")
	ErrWiFiEditPending = errors.New("openwrt: WiFi edit pending recovery")
	wifiSection        = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
)

type WiFiConfig struct {
	Radios   []WiFiRadio   `json:"radios"`
	Networks []WiFiNetwork `json:"networks"`
}

type WiFiRadio struct {
	Settings *WiFiRadioSettings `json:"settings,omitempty"`
	ID       string             `json:"id"`
	Band     string             `json:"band"`
	Disabled bool               `json:"disabled"`
}

// WiFiBandRuntime 只包含频段对应的网卡和固定状态码, 接口名和无线凭据保留在系统内.
type WiFiBandRuntime struct {
	Radio  string `json:"radio"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

type WiFiNetwork struct {
	ID             string            `json:"id"`
	Radio          string            `json:"radio"`
	Secondary      string            `json:"secondary,omitempty"`
	SSID           string            `json:"ssid"`
	Encryption     string            `json:"encryption"`
	Disabled       bool              `json:"disabled"`
	Internet       bool              `json:"internet"`
	LAN            bool              `json:"lan"`
	Admin          bool              `json:"admin"`
	Gateway        string            `json:"gateway,omitempty"`
	CanToggle      bool              `json:"canToggle"`
	CanChangeBands bool              `json:"canChangeBands"`
	Connected      *int              `json:"connected"`
	Runtime        []WiFiBandRuntime `json:"runtime,omitempty"`
}

type WiFiInput struct {
	Disabled   bool   `json:"disabled"`
	Radio      string `json:"radio"`
	Secondary  string `json:"secondary,omitempty"`
	SSID       string `json:"ssid"`
	Encryption string `json:"encryption"`
	Password   string `json:"password"`
	Internet   bool   `json:"internet"`
	LAN        bool   `json:"lan"`
	Admin      bool   `json:"admin"`
}

// WiFiAccessSnapshot 是打开权限弹窗时看到的网段和权限. 空网关表示仍在共享网段.
type WiFiAccessSnapshot struct {
	Gateway              string
	Internet, LAN, Admin bool
}

type WiFiRef struct {
	ID    string `json:"id"`
	Radio string `json:"radio"`
	SSID  string `json:"ssid"`
}

// SSID 的最大长度按 UTF-8 字节数计算, 保留合法的前后空格.
func validSSID(ssid string) bool {
	return len(ssid) <= 32 && utf8.ValidString(ssid) && strings.TrimSpace(ssid) != "" &&
		strings.IndexFunc(ssid, unicode.IsControl) < 0
}

func validWiFiPassword(password string) bool {
	if len(password) < 8 || len(password) > 63 {
		return false
	}
	for _, c := range password {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func ValidWiFiInput(input WiFiInput) bool {
	if !wifiSection.MatchString(input.Radio) || !validSSID(input.SSID) || !validWiFiPassword(input.Password) {
		return false
	}
	if input.Secondary != "" && (!wifiSection.MatchString(input.Secondary) || input.Radio == input.Secondary) {
		return false
	}
	return validWiFiEncryption(input.Encryption)
}

func validWiFiEncryption(mode string) bool {
	return mode == "psk2" || mode == "sae-mixed" || mode == "sae"
}

// 频段组合由实际 radio 的 UCI 配置核对.
func ValidWiFiBands(radios []string) bool {
	return len(radios) >= 1 && len(radios) <= 2 && wifiSection.MatchString(radios[0]) &&
		(len(radios) == 1 || (radios[0] != radios[1] && wifiSection.MatchString(radios[1])))
}

// 启停只更新选中热点的无线接口, 保留原网段和访问权限.
func (c *Client) SetWiFiEnabled(ctx context.Context, ref WiFiRef, enabled bool) error {
	return c.UpdateWiFi(ctx, ref, WiFiUpdate{Enabled: &enabled})
}

func (c *Client) SetWiFiBands(ctx context.Context, ref WiFiRef, radios []string) error {
	return c.UpdateWiFi(ctx, ref, WiFiUpdate{Radios: radios})
}

func ValidWiFiRef(ref WiFiRef) bool {
	return wifiSection.MatchString(ref.ID) && wifiSection.MatchString(ref.Radio) && validSSID(ref.SSID)
}

func (c *Client) AddWiFi(ctx context.Context, input WiFiInput) error {
	if !ValidWiFiInput(input) {
		return ErrInvalidWiFi
	}
	return c.changeWiFi(ctx, wifiChange{Add: &input})
}

// 删除范围来自用户确认的无线设备集合, 其中必须包含原主接口所在的网卡.
func ValidWiFiDelete(ref WiFiRef, expectedRadios []string) bool {
	return ValidWiFiRef(ref) && ValidWiFiBands(expectedRadios) && slices.Contains(expectedRadios, ref.Radio)
}

func (c *Client) DeleteWiFi(ctx context.Context, ref WiFiRef, expectedRadios []string) error {
	if !ValidWiFiDelete(ref, expectedRadios) {
		return ErrInvalidWiFi
	}
	return c.changeWiFi(ctx, wifiChange{Delete: &ref, ExpectedRadios: expectedRadios})
}

func (c *Client) SetWiFiAccess(ctx context.Context, ref WiFiRef, internet bool, lan, admin *bool, expected *WiFiAccessSnapshot) error {
	if !ValidWiFiRef(ref) {
		return ErrInvalidWiFi
	}
	return c.changeWiFi(ctx, wifiChange{Toggle: &ref, Internet: internet, LAN: lan, Admin: admin, expectedAccess: expected})
}
