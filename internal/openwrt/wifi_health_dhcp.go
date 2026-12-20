package openwrt

import (
	"context"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
)

// 只从正式 DHCP 配置和 procd 读取地址池参数及对应的实例名. 带 instance 的
// DHCP 段仅由该实例处理, 其它正在运行的 dnsmasq 可能只负责 DNS.
const wifiHealthDHCPCode = `
let fs = require("fs"), cfg = require("uci").cursor(), name = json(fs.stdin.read("all"));
function done(state) { printf("%J", {state}); exit(0); }
function enabled(value) { return index(["1","yes","on","true"], lc(value || "")) >= 0; }
if (!cfg.load("/etc/config/dhcp")) exit(1);
let pools = [], other = false;
cfg.foreach("dhcp", "dhcp", function(s) { if (s.interface === name) push(pools, s); });
cfg.foreach("dhcp", "odhcpd", function(s) { if (enabled(s.maindhcp)) other = true; });
if (other) done("odhcpd");
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
function instances(service) {
    let result = bus.call("service", "list", {name:service});
    if (bus.error() || type(result) !== "object") exit(1);
    return result[service]?.instances || {};
}
if (fs.stat("/etc/init.d/dhcpd"))
    for (let s in instances("dhcpd")) if (s.running) done("custom");
if (!length(pools)) done("missing");
if (length(pools) !== 1) done("custom");
let p = pools[0];
if (enabled(p.ignore) || p.dhcpv4 === "disabled") done("disabled");
if (!enabled(p.dynamicdhcpv4 || p.dynamicdhcp || "1")) done("static");
if (p.tag || p.networkid && p.networkid !== name || p.netmask && p.netmask !== "255.255.255.0" ||
    p.dhcpv4 && p.dhcpv4 !== "server" || !match(p.start || "100", /^[0-9]{1,3}$/) ||
    !match(p.limit || "150", /^[0-9]{1,3}$/)) done("custom");
let ids = [], unknown = false;
for (let id, s in instances("dnsmasq")) {
    if (p.instance && p.instance !== id || s.running === false) continue;
    let cmd = s.command;
    // 仅接受 OpenWrt 按实例生成的文件. 路径由程序拼接, 命令参数留在本机.
    if (s.running !== true || !(s.pid > 0) || type(cmd) !== "array" ||
        cmd[0] !== "/usr/sbin/dnsmasq" || cmd[1] !== "-C" || rindex(cmd, "-C") !== 1 ||
        cmd[2] !== "/var/etc/dnsmasq.conf." + id) unknown = true;
    else push(ids, id);
}
if (!length(ids) && !unknown) done("stopped");
printf("%J", {state:"check", ids, unknown, start:int(p.start || "100"), count:int(p.limit || "150")});
`

type wifiDHCPPools struct {
	State        string
	IDs          []string
	Unknown      bool
	Start, Count int
}

func (c *Client) wifiHealthDHCP(ctx context.Context, name, gateway string) WiFiHealthCheck {
	unknown := healthCheck("dhcp", "unknown", "无法确认 DHCP 地址池, 请检查 dnsmasq 的运行配置.")
	ip, err := netip.ParseAddr(gateway)
	if !wifiManagedName.MatchString(name) || err != nil || !ip.Is4() || !ip.IsPrivate() {
		return unknown
	}
	var pools wifiDHCPPools
	if c.runUCIScript(ctx, wifiHealthDHCPCode, name, &pools) != nil {
		return unknown
	}
	fail := func(detail string) WiFiHealthCheck { return healthCheck("dhcp", "fail", detail) }
	switch pools.State {
	case "missing":
		return fail("缺少此 WiFi 的 DHCP 配置, 请在 LuCI 中检查接口的 DHCP 服务器.")
	case "disabled":
		return fail("此 WiFi 已关闭 DHCPv4, 请在 LuCI 中启用.")
	case "static":
		return fail("仅分配静态租约, 请核对设备绑定或启用动态分配.")
	case "stopped":
		return fail("对应的 dnsmasq 实例未运行, 请在 LuCI 中检查服务状态.")
	case "odhcpd":
		return healthCheck("dhcp", "unknown", "已指定 odhcpd 提供 DHCPv4, 请核对其地址池.")
	case "custom":
		return healthCheck("dhcp", "unknown", "使用自定义 DHCP 配置, 请在 LuCI 中核对分配范围.")
	case "check":
	default:
		return unknown
	}
	// 受管网段均为 /24. 服务已启动时, 接口尚未就绪仍可能让 OpenWrt 跳过该网段.
	if len(pools.IDs) == 0 || len(pools.IDs) > 16 || pools.Start < 1 || pools.Count < 1 ||
		pools.Start > 254 || pools.Count > 255-pools.Start {
		return unknown
	}
	base := gateway[:strings.LastIndexByte(gateway, '.')+1]
	first, last := base+strconv.Itoa(pools.Start), base+strconv.Itoa(pools.Start+pools.Count-1)
	want := "dhcp-range=set:" + name + "," + first + "," + last + ",255.255.255.0,"
	found, excluded := 0, false
	for _, id := range pools.IDs {
		if ctx.Err() != nil || len(id) > 128 || !wifiSection.MatchString(id) {
			return unknown
		}
		path := filepath.Join(c.wifiRoot, "/var/etc/dnsmasq.conf."+id)
		data, err := readManagedFile(path, inspectAsset, 256<<10, func(b []byte) bool { return len(b) > 0 })
		if err != nil {
			pools.Unknown = true
			continue
		}
		match, allowed := wifiDHCPRange(string(data), want, "br-"+name)
		if match && allowed {
			found++
		} else if match {
			excluded = true
		}
	}
	switch {
	case found == 1:
		return healthCheck("dhcp", "pass", "dnsmasq 地址池为 "+first+" - "+last+".")
	case found > 1:
		return healthCheck("dhcp", "unknown", "多个 dnsmasq 实例配置了此地址池, 请核对接口绑定.")
	case pools.Unknown:
		return unknown
	case excluded:
		return fail("dnsmasq 排除了此 WiFi 的网桥, 请核对接口绑定.")
	default:
		return fail("dnsmasq 运行配置缺少匹配的地址池, 请确认网桥就绪后重载服务.")
	}
}

// 同一实例的监听限制和地址池必须同时匹配. 其它接口的地址池及注释均跳过.
func wifiDHCPRange(config, want, bridge string) (match, allowed bool) {
	restricted, included, excluded := false, false, false
	for line := range strings.Lines(config) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, want) {
			match = true
		}
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "interface", "except-interface", "no-dhcp-interface", "no-dhcpv4-interface":
			restricted = restricted || key == "interface"
			for pattern := range strings.SplitSeq(value, ",") {
				if ok, _ := filepath.Match(pattern, bridge); ok {
					included = included || key == "interface"
					excluded = excluded || key != "interface"
				}
			}
		}
	}
	return match, !excluded && (!restricted || included)
}
