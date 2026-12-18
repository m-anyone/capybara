package openwrt

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// 选取与活动路由及已配置的静态网段均无重叠的私有 /24.
func localGateway(routes string) string {
	var used []netip.Prefix
	for token := range strings.FieldsSeq(routes) {
		if subnet, err := netip.ParsePrefix(token); err == nil && subnet.Bits() > 0 {
			used = append(used, subnet)
		} else if addr, err := netip.ParseAddr(token); err == nil {
			used = append(used, netip.PrefixFrom(addr, 32))
		}
	}
	for _, block := range []string{"192.168", "172.31", "10.239"} {
	candidate:
		for i := 240; i < 255; i++ {
			ip := fmt.Sprintf("%s.%d.1", block, i)
			subnet := netip.PrefixFrom(netip.MustParseAddr(ip), 24)
			for _, occupied := range used {
				if subnet.Overlaps(occupied) {
					continue candidate
				}
			}
			return ip
		}
	}
	return ""
}

func (c *Client) localCommand(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	var out statusBuffer
	cmd.Stdout = &out
	if c.run(cmd) != nil {
		return "", errUnavailable
	}
	return string(out), nil
}

// 将未启动的 UCI 接口也列入选址范围. OpenWrt 支持 CIDR, 点分十进制和掩码位数.
type wifiAddress struct {
	IP   string `json:"ip"`
	Mask string `json:"mask"`
}

func (c *Client) wifiGateway(ctx context.Context, addresses []wifiAddress) (string, error) {
	routes, err := c.localCommand(ctx, "/sbin/ip", "-4", "route", "show", "table", "all")
	if err != nil || strings.TrimSpace(routes) == "" {
		return "", errUnavailable
	}
	for _, addr := range addresses {
		if _, err := netip.ParsePrefix(addr.IP); err == nil {
			routes += " " + addr.IP
			continue
		}
		ip, err := netip.ParseAddr(addr.IP)
		if err != nil || !ip.Is4() {
			continue
		}
		bits, err := strconv.Atoi(addr.Mask)
		if mask := net.ParseIP(addr.Mask).To4(); mask != nil {
			bits, _ = net.IPMask(mask).Size()
		} else if err != nil || bits <= 0 || bits > 32 {
			bits = 24
		}
		if bits == 0 {
			return "", ErrWiFiConflict
		}
		routes += " " + netip.PrefixFrom(ip, bits).Masked().String()
	}
	gateway := localGateway(routes)
	if gateway == "" {
		return "", ErrWiFiConflict
	}
	return gateway, nil
}
