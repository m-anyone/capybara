package openwrt

import (
	"context"
	"strings"
)

// 权限编辑仅重载防火墙. 创建和删除网段时再刷新 netifd 和 DHCP.
func (c *Client) reloadZone(ctx context.Context, network bool) error {
	commands := [][]string{{"/sbin/fw4", "check"}}
	if network {
		commands = append(commands, []string{"/bin/ubus", "call", "network", "reload"})
	}
	commands = append(commands, []string{"/etc/init.d/firewall", "reload"})
	if network {
		commands = append(commands, []string{"/etc/init.d/dnsmasq", "reload"})
	}
	for _, cmd := range commands {
		if _, err := c.localCommand(ctx, cmd[0], cmd[1:]...); err != nil {
			return err
		}
	}
	return nil
}

func zoneJump(allow bool, target string) string {
	if allow {
		return "jump accept_to_" + target
	}
	return "jump reject_to_" + target
}

// 核对实际注册的网桥、双向 LAN 和公网规则. 缺少兜底拒绝规则时中止应用.
func (c *Client) checkZone(ctx context.Context, name string, zone wifiZone) error {
	read := func(chain string) (string, error) {
		return c.localCommand(ctx, "/usr/sbin/nft", "list", "chain", "inet", "fw4", chain)
	}
	forward, err := read("forward")
	if err != nil {
		return err
	}
	if !strings.Contains(forward, `iifname "br-`+name+`" jump forward_`+name) {
		return errUnavailable
	}
	local, err := read("forward_" + name)
	if err != nil {
		return err
	}
	wired, err := read("forward_lan")
	if err != nil {
		return err
	}
	input, err := read("input_" + name)
	if err != nil {
		return err
	}
	admin := "jump handle_reject"
	if zone.Admin {
		admin = " accept"
	}
	rule := func(data, key, jump string) bool {
		for line := range strings.Lines(data) {
			if strings.Contains(line, name+"_"+key+`"`) && strings.Contains(line, jump+" ") {
				return true
			}
		}
		return false
	}
	if !rule(input, "admin", admin) || !rule(local, "lan", zoneJump(zone.LAN, "lan")) || !rule(local, "wan", zoneJump(zone.Internet, "wan")) ||
		!rule(local, "block", "jump handle_reject") || !rule(wired, "wired", zoneJump(zone.LAN, name)) {
		return errUnavailable
	}
	return nil
}
