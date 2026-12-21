package openwrt

// 以正式 DHCP 配置和 netifd 的当前地址为准. 只向 Go 返回目标设备的位置,
// 校验冲突所需的租约和邻居, 以及路由器已占用的地址.
const deviceIPNetworkCode = `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor(), req = json(fs.stdin.read("all"));
if (length(uci.cursor().changes("dhcp"))) { print('{"pending":true}'); exit(0); }
if (!cfg.load("/etc/config/dhcp") || !cfg.load("/etc/config/firewall")) exit(1);
function enabled(s) { return index(["1","true","on","yes"], lc(s || "")) >= 0; }
function list(s) { return type(s) === "array" ? s : split(s || "", /[ \t]+/); }
let pools = {}, uplinks = {}, outside = {}, servers = {};
cfg.foreach("dhcp", "dnsmasq", function(s) {
    if (!enabled(s.disabled)) servers[s[".name"]] = true;
});
cfg.foreach("dhcp", "dhcp", function(s) {
    // dynamicdhcp 关闭后仍可通过静态租约分配地址.
    if (s.interface && !enabled(s.ignore) && !enabled(s.disabled) &&
        (!s.instance || servers[s.instance]) && (!s.dhcpv4 || s.dhcpv4 === "server"))
        pools[s.interface] = true;
});
cfg.foreach("firewall", "zone", function(s) {
    if (s.name !== "wan" && s.name !== "wan6") return;
    for (let name in list(s.network)) uplinks[name] = true;
    for (let dev in list(s.device)) outside[dev] = true;
});
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
function call(obj, method, args) { return bus.call(obj, method, args || {}) || {}; }
let interfaces = call("network.interface", "dump").interface;
let ports = call("luci-rpc", "getNetworkDevices");
let live = call("luci-rpc", "getDHCPLeases", {family:4}).dhcp_leases;
if (type(interfaces) !== "array" || type(live) !== "array") exit(1);
let gateways = [], leases = [];
for (let l in live)
    if (l.expires !== 0 && l.ipaddr && (lc(l.macaddr || "") === req.mac || l.ipaddr === req.ip))
        push(leases, {mac:l.macaddr, ip:l.ipaddr});
// 同一物理设备可能由多个接口使用. 先完整识别 WAN, 再收集各 DHCP 接口.
for (let net in interfaces) {
    for (let a in net["ipv4-address"] || []) push(gateways, a.address);
    let wan = uplinks[net.interface] || match(net.interface || "", /^(w?wan|.*_wan)/i);
    for (let route in net.route || []) if (route.mask === 0) wan = true;
    if (wan) for (let dev in [net.device, net.l3_device]) if (dev) outside[dev] = true;
}
` + deviceStationsCode + `
let networks = [], wireless = {};
for (let s in stations) if (lc(s.mac) === req.mac) wireless[s.dev] = true;
let attached = [], devices = {};
for (let net in interfaces) {
    let name = net.interface, device = net.l3_device || net.device;
    if (!device) continue;
    devices[name] = device;
    let members = ports[device]?.ports || [];
    if (wireless[device] || length(filter(members, dev => wireless[dev]))) push(attached, device);
    if (!pools[name] || !net.up || net.pending || net.proto !== "static" || outside[device] ||
        match(device, /^(lo$|tun|tap|wg|ppp|veth|tailscale|zt|gre|vxlan|ifb|docker|br-docker)/)) continue;
    // dnsmasq 的 network_get_subnet 取首个 IPv4 网段. 同一接口的其它本机地址仍保留.
    let addr = (net["ipv4-address"] || [])[0];
    if (addr) push(networks, {device, gateway:addr.address, mask:addr.mask,
        members:filter(members, dev => !outside[dev] && !ports[dev]?.wireless)});
}
// 刚接入或正在重载时, 网桥成员快照可能落后于 hostapd. 用 netifd 的 AP 绑定补足.
if (!length(attached) && length(wireless))
    for (let id, radio in call("network.wireless", "status"))
        for (let iface in radio.interfaces || [])
            if (wireless[iface.ifname])
                for (let name in list(iface.config?.network))
                    if (devices[name]) push(attached, devices[name]);
let f = fs.popen("/sbin/ip -4 neigh show", "r");
if (!f) exit(1);
let neighbors = f.read("all") || "";
if (f.close() !== 0) exit(1);
printf("%J", {networks, gateways, attached, leases, neighbors});
`
