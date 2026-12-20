package openwrt

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
)

var wifiRuleCounter = regexp.MustCompile(`\bcounter( packets [0-9]+ bytes [0-9]+)? `)

// 从同一份内核快照中截取当前热点涉及的链. 逐行处理, 保留规则顺序和行内接口集合.
func wifiFirewallChains(table, name string) map[string][]string {
	chains := map[string][]string{
		"input": nil, "forward": nil, "accept_to_wan": nil,
		"input_" + name: nil, "forward_" + name: nil,
	}
	var chain string
	for line := range strings.Lines(table) {
		line = strings.TrimSpace(line)
		if header, ok := strings.CutPrefix(line, "chain "); ok {
			chain = strings.TrimSuffix(header, " {")
			continue
		}
		if line == "}" {
			chain = ""
		}
		if _, ok := chains[chain]; !ok || line == "" {
			continue
		}
		// inet 中的通用规则和 IPv4 规则都覆盖该热点. 保留 IPv6 限定和其它匹配条件.
		expr, comment, _ := strings.Cut(line, " comment ")
		expr = wifiRuleCounter.ReplaceAllString(expr, "")
		// nft -n 在部分系统上将 ipv4 显示为协议族编号 2.
		expr = strings.TrimPrefix(strings.TrimPrefix(expr, "meta nfproto ipv4 "), "meta nfproto 2 ")
		if comment != "" && (chain == "input_"+name || chain == "forward_"+name) {
			expr += " comment " + comment
		}
		chains[chain] = append(chains[chain], expr)
	}
	return chains
}

// 只认明确的提前拒绝. 带其它条件的规则 (例如 ct state invalid drop) 交给 fw4 处理.
func wifiRuleDenied(rule, condition string) bool {
	expr, _, _ := strings.Cut(rule, " comment ")
	switch strings.TrimPrefix(expr, condition+" ") {
	case "drop", "reject", "jump handle_reject", "return":
		return true
	}
	return false
}

func wifiRuleActive(rules []string, condition, action string) bool {
	for _, rule := range rules {
		if rule == condition+" "+action {
			return true
		}
		if wifiRuleDenied(rule, condition) {
			return false
		}
	}
	return false
}

func (c *Client) wifiHealthFirewall(ctx context.Context, name string, zone wifiZone) WiFiHealthCheck {
	if !wifiManagedName.MatchString(name) {
		return healthCheck("firewall", "unknown", "请在 OpenWrt 核对此 WiFi 的独立防火墙区域.")
	}
	// 两次只读命令共用预算, 留出重新核对热点版本的时间.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	table, err := c.localCommand(ctx, "/usr/sbin/nft", "-n", "list", "table", "inet", "fw4")
	if err != nil || !strings.Contains(table, "table inet fw4 {") {
		return healthCheck("firewall", "unknown", "读取防火墙规则失败. 请检查 OpenWrt 防火墙服务后重试.")
	}
	chains := wifiFirewallChains(table, name)
	bridge := `iifname "br-` + name + `"`
	if !wifiRuleActive(chains["input"], bridge, "jump input_"+name) {
		return healthCheck("firewall", "fail", "网桥入站规则未生效. 请核对防火墙区域和规则顺序.")
	}
	if !wifiRuleActive(chains["forward"], bridge, "jump forward_"+name) {
		return healthCheck("firewall", "fail", "网桥转发规则未生效. 请核对防火墙区域和规则顺序.")
	}
	rule := func(key, action string) string {
		return action + ` comment "!fw4: ` + name + "_" + key + `"`
	}
	input := chains["input_"+name]
	if !wifiRuleActive(input, "udp dport 67", rule("dhcp", "accept")) {
		return healthCheck("firewall", "fail", "DHCP 放行规则未生效. 请检查到路由器的 UDP 67 端口和规则顺序.")
	}
	if !wifiRuleActive(input, "udp dport 53", rule("dns", "accept")) ||
		!wifiRuleActive(input, "tcp dport 53", rule("dns", "accept")) {
		return healthCheck("firewall", "fail", "DNS 放行规则异常. 请检查到路由器的 TCP/UDP 53 端口和规则顺序.")
	}
	forward := chains["forward_"+name]
	wan := slices.Index(forward, rule("wan", zoneJump(zone.Internet, "wan")))
	block := slices.Index(forward, rule("block", "jump handle_reject"))
	switch {
	case wan < 0:
		return healthCheck("firewall", "fail", "WAN 转发规则与公网权限不一致. 请核对此 WiFi 的公网开关和防火墙规则.")
	case block < 0:
		return healthCheck("firewall", "fail", "缺少热点隔离规则. 请检查此 WiFi 转发链末尾的拒绝规则.")
	case block < wan:
		return healthCheck("firewall", "fail", "热点隔离规则先于 WAN 规则生效. 请将 WAN 规则移到隔离规则之前.")
	case slices.ContainsFunc(forward[:wan], func(r string) bool {
		expr, _, _ := strings.Cut(r, " comment ")
		return wifiRuleDenied(expr, bridge) || expr == zoneJump(!zone.Internet, "wan") || expr == "accept"
	}):
		return healthCheck("firewall", "fail", "其它转发规则提前生效. 请检查此 WiFi 的 WAN 规则顺序.")
	case !zone.Internet:
		return healthCheck("firewall", "pass", "DHCP 和 DNS 已放行, 公网转发按设置关闭.")
	}
	return c.wifiHealthWAN(ctx, zone.Gateway, chains["accept_to_wan"])
}

// 使用与公网探测相同的 IPv4 目标核对出口. 只检查路由结果, 保留多 WAN 的其它选路.
func (c *Client) wifiHealthWAN(ctx context.Context, gateway string, rules []string) WiFiHealthCheck {
	if len(rules) == 0 {
		return healthCheck("firewall", "fail", "缺少 WAN 出口放行规则. 请检查 WAN 接口及其防火墙区域.")
	}
	ip, err := netip.ParseAddr(gateway)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return healthCheck("firewall", "unknown", "请核对独立网段的 IPv4 网关后重新检查出口.")
	}
	route, err := c.localCommand(ctx, "/sbin/ip", "-4", "route", "get", "1.1.1.1", "from", ip.String())
	fields := strings.Fields(route)
	i := slices.Index(fields, "dev")
	if err != nil || i < 0 || i+1 >= len(fields) {
		return healthCheck("firewall", "unknown", "无法确认 IPv4 出口. 请检查 WAN 连接和默认路由.")
	}
	// fw4 会将多个出口合并成匿名集合. 仅匹配明确允许该接口的规则.
	dev := `"` + fields[i+1] + `"`
	for _, rule := range rules {
		if wifiRuleDenied(rule, "oifname "+dev) {
			return healthCheck("firewall", "fail", "当前 IPv4 出口提前被拒绝. 请检查 WAN 放行规则的顺序.")
		}
		devices, ok := strings.CutPrefix(rule, "oifname ")
		if !ok || !strings.HasSuffix(devices, " accept") {
			continue
		}
		devices = strings.TrimSuffix(devices, " accept")
		devices = strings.TrimSuffix(strings.TrimPrefix(devices, "{ "), " }")
		if slices.Contains(strings.Split(devices, ", "), dev) {
			return healthCheck("firewall", "pass", "DHCP 和 DNS 已放行, WAN 转发规则匹配当前 IPv4 出口.")
		}
	}
	return healthCheck("firewall", "unknown", "到 1.1.1.1 的出口未匹配 WAN 放行规则. 请核对 WAN 区域和策略路由.")
}
