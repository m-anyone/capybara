package openwrt

import (
	"net"
	"strings"
)

type Device struct {
	MAC              string   `json:"mac"`
	Hostname         string   `json:"hostname"`
	Addresses        []string `json:"addresses"`
	FixedIP          string   `json:"fixedIp,omitempty"`
	Connection       string   `json:"connection"`
	Interface        string   `json:"interface"`
	SSID             string   `json:"ssid"`
	Band             string   `json:"band,omitempty"`
	Signal           *int     `json:"signal"`
	ConnectedSeconds *uint64  `json:"connectedSeconds"`
}

// DeviceMAC 只接受冒号分隔的单播设备地址, 统一小写以合并不同来源的同一台设备.
func DeviceMAC(raw string) string {
	if len(raw) != 17 || raw[2] != ':' || raw == "00:00:00:00:00:00" {
		return ""
	}
	mac, err := net.ParseMAC(raw)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 {
		return ""
	}
	return strings.ToLower(raw)
}
