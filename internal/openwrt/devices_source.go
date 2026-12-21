package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"time"
)

// 列表和状态页共用内网接口, 无线关联和邻居表, 由 Go 合并网桥转发表并按 MAC 去重.
const deviceLinksCode = `
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
function call(obj, method, args) {
    return bus.call(obj, method, args || {}) || {};
}
let fs = require("fs");
let links = call("luci-rpc", "getNetworkDevices");
let networks = call("network.interface", "dump").interface;
if (!length(links) || type(networks) != "array") exit(1);

let uplinks = {};
let uci = require("uci").cursor();
uci.foreach("firewall", "zone", function(z) {
    if (z.name != "wan") return;
    let nets = type(z.network) == "array" ? z.network : split(z.network || "", " ");
    for (let net in nets) uplinks[net] = true;
});
let lan = [], wan = [], ports = {};
for (let net in networks) {
    let name = net.interface || "";
    let outside = uplinks[name] || match(name, /^(w?wan|.*_wan)/i);
    for (let route in net.route || [])
        if (route.mask === 0) outside = true;
    for (let dev in [net.device, net.l3_device]) {
        if (!dev) continue;
        if (outside) push(wan, dev);
        else if (net.up && (net.proto == "static" || net.proto == "none")) push(lan, dev);
    }
}
for (let name, link in links) {
    let flags = link.flags || {};
    ports[name] = {
        mac:link.mac, up:link.up && link.link?.carrier !== false,
        wired:link.type == 1 && !flags.loopback && !flags.pointtopoint && !flags.noarp &&
            index(["ethernet", "dsa", "vlan", "8021q", "8021ad"], lc(link.devtype || "")) >= 0,
        bridge:link.bridge, wireless:link.wireless, members:link.ports
    };
}
`

const deviceNeighborsCode = `
let neighbors = "";
let f = fs.popen("/sbin/ip -4 neigh show; /sbin/ip -6 neigh show", "r");
if (f) { neighbors = f.read("all"); f.close(); }
`

// 仅设备列表需要用主机名和租约补充在线设备的信息.
const devicesCode = deviceLinksCode + deviceStationsCode + deviceHostHelpers + `
let hints = {}, fixed = {}, leases = [];
for (let mac, hint in call("luci-rpc", "getHostHints"))
    if (hint.name) hints[lc(mac)] = hint.name;
// 按 MAC 优先展示正式配置. 旧租约和反向 DNS 结果可能一直保留到客户端续租.
if (uci.load("/etc/config/dhcp")) {
    for (let mac, record in deviceHostRecords(uci)) {
        if (record.hostname) hints[mac] = record.hostname;
        if (type(record.ip) === "string") fixed[mac] = record.ip;
    }
}
let dhcp = call("luci-rpc", "getDHCPLeases");
for (let list in [dhcp.dhcp_leases, dhcp.dhcp6_leases]) {
    for (let l in list || []) {
        if (!l.macaddr || l.expires === 0) continue;
        push(leases, {mac:l.macaddr, name:l.hostname, ip:l.ipaddr || l.ip6addr, ips:l.ip6addrs});
    }
}
` + deviceNeighborsCode + `
printf("%J", {lan, wan, ports, stations, hints, fixed, leases, neighbors});
`

// 同名 WiFi 可能跨多个频段. 回退到 netifd 时用接口名关联, 并且每次快照最多查询一次.
const deviceStationsCode = `let stationDetails = true;` + deviceAssociationsCode

const deviceAssociationsCode = `
let wifi = {}, stations = [], bands;
function configuredBand(dev) {
    if (!bands) {
        bands = {};
        for (let id, radio in call("network.wireless", "status"))
            for (let iface in radio.interfaces || [])
                if (iface.ifname) bands[iface.ifname] = radio.config?.band || radio.band;
    }
    return bands[dev] || "";
}
for (let obj in bus.list())
    if (index(obj, "hostapd.") == 0) wifi[substr(obj, 8)] = true;
for (let dev in call("iwinfo", "devices").devices || [])
    if (!wifi[dev]) wifi[dev] = false;
for (let dev, hostapd in wifi) {
    let args = {device:dev};
    let info = stationDetails || !hostapd ? call("iwinfo", "info", args) : {};
    if (ports[dev]) ports[dev].wireless = true;
    if (!hostapd && info.mode != "Master" && info.mode != "AP") continue;
    let obj = "hostapd." + dev;
    let ap = hostapd ? call(obj, "get_clients") : {};
    let status = stationDetails && hostapd && (!info.ssid || !(info.frequency || ap.freq)) ? call(obj, "get_status") : {};
    let ssid = info.ssid || status.ssid;
    let frequency = info.frequency || ap.freq || status.freq || 0;
    let band = !stationDetails || frequency ? "" : configuredBand(dev);
    let station = function(mac, s) {
        if (!stationDetails) return {mac, dev};
        return {mac, dev, ssid, frequency, band, signal:s.signal, seconds:s.connected_time};
    };
    for (let mac, s in ap.clients || {}) {
        if (s.assoc === false || s.assoc === 0) continue;
        push(stations, station(mac, s));
    }
    for (let s in call("iwinfo", "assoclist", args).results || [])
        push(stations, station(s.mac, s));
}
`

func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	return c.readDevices(ctx, devicesCode)
}

func (c *Client) readDevices(ctx context.Context, code string) ([]Device, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", code)
	var buf statusBuffer
	cmd.Stdout = &buf
	if err := c.run(cmd); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errResponse) {
			return nil, errResponse
		}
		return nil, errUnavailable
	}
	var snapshot deviceSnapshot
	if json.Unmarshal(buf, &snapshot) != nil || len(snapshot.Ports) == 0 {
		return nil, errResponse
	}
	return snapshot.devices(os.DirFS("/sys/class/net")), nil
}
