package openwrt

import (
	"context"
	"regexp"
	"slices"
)

// 使用实际运行中的内网三层接口, 包括访客网络和各个独立 WiFi 网桥. 以防火墙区域、
// 默认路由和设备名识别外网. 各桥只挂逻辑口, 确保数据包只计一次.
const limitNetworkCode = `
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
let networks = bus.call("network.interface", "dump", {})?.interface;
let links = bus.call("luci-rpc", "getNetworkDevices", {});
if (type(networks) != "array" || !length(links)) exit(1);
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
    let link = links[dev], flags = link?.flags || {};
    if (!link || !link.up || flags.loopback || flags.pointtopoint || flags.noarp) continue;
    if (match(dev, /^(lo$|tun|tap|wg|ppp|veth|tailscale|zt|gre|vxlan|ifb|docker|br-docker)/)) continue;
    if (link.bridge || link.wireless || (link.type == 1 &&
        index(["ethernet","dsa","vlan","8021q","8021ad"], lc(link.devtype || "")) >= 0)) push(devices, dev);
}
printf("%J", {devices:filter(devices, dev => !outside[dev]),offloading});
`

type limitNetwork struct {
	Devices    []string
	Offloading bool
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
