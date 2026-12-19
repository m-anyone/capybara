package openwrt

import (
	"context"
	"regexp"
	"slices"
)

// 使用实际运行中的内网三层接口, 包括访客网络和各个独立 WiFi 网桥. 以防火墙区域、
// 默认路由和设备名识别外网. 各桥只挂逻辑口, 确保数据包只计一次.
const limitDevicesCode = `
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
let networks = bus.call("network.interface", "dump", {})?.interface;
if (type(networks) != "array") exit(1);
let files = require("fs");
let config = require("uci").cursor(), uplinks = {}, outside = {}, devices = [];
if (!config.load("/etc/config/firewall")) exit(1);
config.foreach("firewall", "zone", function(s) {
    if (s.name != "wan") return;
    for (let name in type(s.network) == "array" ? s.network : split(s.network || "", " ")) uplinks[name] = true;
});
let offloading = false;
config.foreach("firewall", "defaults", function(s) {
    for (let value in [s.flow_offloading, s.flow_offloading_hw])
        if (index(["1","true","on","yes"], lc(value || "")) >= 0) offloading = true;
});
for (let net in networks) {
    let name = net.interface || "", dev = net.l3_device || net.device;
    if (!dev) continue;
    let wan = uplinks[name] || match(name, /^(w?wan|.*_wan)/i);
    for (let route in net.route || []) if (route.mask === 0) wan = true;
    if (wan) { outside[dev] = true; outside[net.device || dev] = true; continue; }
    if (!net.up || (net.proto != "static" && net.proto != "none")) continue;
    if (!match(dev, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/)) continue;
    // 直接检查内核接口, 便于开机初期在 rpcd 之前加载. Ethernet 包括 bridge、无线和 VLAN.
    let base = "/sys/class/net/" + dev;
    let flags = int(trim(files.readfile(base + "/flags") || "0"), 16);
    if (!(flags & 1) || (flags & 0x98) || trim(files.readfile(base + "/type") || "") !== "1") continue;
    if (match(dev, /^(lo$|tun|tap|wg|ppp|veth|tailscale|zt|gre|vxlan|ifb|docker|br-docker)/)) continue;
    push(devices, dev);
}
let localPorts = filter(devices, dev => !outside[dev]);
`
const limitNetworkCode = limitDevicesCode + `
let inc = config.get_all("firewall", "capybara_limits");
// 规则表可在内核中短暂残留. 管理页同时检查系统重载入口.
let registered = inc != null && inc[".type"] === "include" && inc.path === "` + LimitHookPath + `" &&
    inc.type === "script" && inc.fw4_compatible === "1" && inc.enabled !== "0";
printf("%J", {devices:localPorts,offloading,registered});
`

type limitNetwork struct {
	Devices    []string
	Offloading bool
	Registered bool
}

var limitInterface = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$`)

func (c *Client) limitNetwork(ctx context.Context) (limitNetwork, error) {
	var net limitNetwork
	if err := c.runUCIScript(ctx, limitNetworkCode, nil, &net); err != nil || len(net.Devices) == 0 {
		return net, ErrLimitUnavailable
	}
	slices.Sort(net.Devices)
	net.Devices = slices.Compact(net.Devices)
	return net, nil
}
