package openwrt

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrDeviceHostnameUnsupported = errors.New("openwrt: ambiguous or unsupported DHCP host")
	ErrDeviceHostnameRecovery    = errors.New("openwrt: device hostname recovery pending")
	ErrDeviceHostnameBlocked     = fmt.Errorf("%w: check DHCP configuration or recovery record", ErrDeviceHostnameRecovery)
	dhcpReservedName             = regexp.MustCompile("(?i)^(ignore|infinite|[0-9]+[smhdw]?)$")
)

// dnsmasq 将部分标签解释成租期或停用指令. 空字符串表示恢复自动识别.
func ValidDeviceHostname(name string) bool {
	return name == "" || ValidHostname(name) && !dhcpReservedName.MatchString(name)
}

type DeviceHostnameState struct {
	MAC      string `json:"mac"`
	Hostname string `json:"hostname"`
	Revision string `json:"revision"`
}

type deviceNameRecord struct {
	Kind     string `json:"kind"`
	Hostname string `json:"hostname"`
}

func (r deviceNameRecord) valid() bool {
	if len(r.Hostname) > 253 || !utf8.ValidString(r.Hostname) || strings.IndexFunc(r.Hostname, unicode.IsControl) >= 0 {
		return false
	}
	switch r.Kind {
	case "absent":
		return r.Hostname == ""
	case "managed":
		return r.Hostname != ""
	case "existing":
		return true
	}
	return false
}

// 版本仅覆盖本机的名称和配置归属. 同一租约的地址和租期始终沿用 UCI 现场值.
func (r deviceNameRecord) state(mac string) DeviceHostnameState {
	return DeviceHostnameState{mac, r.Hostname, Revision([]string{mac, r.Kind, r.Hostname})}
}

func (r deviceNameRecord) withName(name string) deviceNameRecord {
	if r.Kind != "existing" {
		r.Kind = "managed"
		if name == "" {
			r.Kind = "absent"
		}
	}
	r.Hostname = name
	return r
}

func lockDeviceHostname(ctx context.Context) (func(), error) {
	// WiFi 网段, DNS 映射和设备名都提交 dhcp 包.
	select {
	case dhcpWrites <- struct{}{}:
		return func() { <-dhcpWrites }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) DeviceHostname(ctx context.Context, mac string) (DeviceHostnameState, error) {
	mac = DeviceMAC(mac)
	if mac == "" {
		return DeviceHostnameState{}, ErrInvalidHostname
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	unlock, err := lockDeviceHostname(ctx)
	if err != nil {
		return DeviceHostnameState{}, err
	}
	defer unlock()
	current, err := c.readDeviceName(ctx, mac)
	if err != nil {
		return DeviceHostnameState{}, err
	}
	return current.state(mac), nil
}

func (c *Client) SetDeviceHostname(ctx context.Context, mac, revision, hostname string) (DeviceHostnameState, error) {
	mac = DeviceMAC(mac)
	if mac == "" || !ValidRevision(revision) || !ValidDeviceHostname(hostname) {
		return DeviceHostnameState{}, ErrInvalidHostname
	}
	ctx, cancel := context.WithTimeout(ctx, 16*time.Second)
	defer cancel()
	unlock, err := lockDeviceHostname(ctx)
	if err != nil {
		return DeviceHostnameState{}, err
	}
	defer unlock()
	if err := c.resumeDeviceName(ctx); err != nil {
		return DeviceHostnameState{}, err
	}
	current, err := c.readDeviceName(ctx, mac)
	if err != nil {
		return DeviceHostnameState{}, err
	}
	state := current.state(mac)
	if state.Revision != revision {
		return state, ErrHostnameChanged
	}
	if current.Hostname == hostname {
		return state, nil
	}
	actual, err := c.applyDeviceName(ctx, deviceNameChange{mac, current, current.withName(hostname)})
	if err != nil && !errors.Is(err, ErrHostnameChanged) {
		return DeviceHostnameState{}, err
	}
	return actual.state(mac), err
}
