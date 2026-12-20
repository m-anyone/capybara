#!/bin/sh
# capybara-access-v2
(
    /usr/bin/ucode - <<'CAPYBARA_ACCESS'
let checkOnly = false;
let fs = require("fs"), cfg = require("uci").cursor();
let lockPath = "/var/run/capybara-access.lock";
let entry = fs.lstat(lockPath);
if (entry && entry.type !== "file") exit(1);
let lock = fs.open(lockPath, "a", 384);
if (!lock || !lock.lock("x")) exit(1);

function wifiPolicy(name) {
    if (!name || !match(name, /^cbw[0-9a-f]{8}$/)) return null;
    let net = cfg.get_all("network", name);
    let zone = cfg.get_all("firewall", name);
    if (net?.device !== "br-" + name || zone?.name !== name || !net.ipaddr) return null;
    function enabled(id, src, dest) {
        let r = cfg.get_all("firewall", name + "_" + id);
        return r?.src === src && r.dest === dest && r.target === "ACCEPT";
    }
    return {
        gateway: net.ipaddr,
        ports: cfg.get("firewall", name + "_admin", "dest_port"),
        internet: enabled("wan", name, "wan"),
        admin: enabled("admin", name, null),
        lan: enabled("lan", name, "lan") && enabled("wired", "lan", name)
    };
}
// 独立网桥按热点授权, 原生 LAN 按现有区域策略处理. 整批规则由 nft 原子提交.
function accessRules(lan, ports, wifi, management, bridgeMAC, inheritLAN) {
    function device(name) {
        if (type(name) !== "string" || name === "lo") exit(1);
        let m = match(name, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/);
        if (!m || m[0] !== name) exit(1);
    }
    device(lan);
    if (type(ports) !== "array" || type(wifi) !== "array" ||
        type(management) !== "array" || !length(management)) exit(1);
    let tcp = [], wired = [], allowed = [];
    for (let port in management) {
        if (type(port) !== "int" || port < 1 || port > 65535) exit(1);
        if (index(tcp, port) < 0) push(tcp, port);
    }
    for (let dev in ports) {
        device(dev);
        if (index(wired, dev) < 0) push(wired, dev);
    }
    for (let dev in wifi) {
        device(dev);
        if (!match(dev, /^br-cbw[0-9a-f]{8}$/) || dev === lan || index(wired, dev) >= 0) exit(1);
        if (index(allowed, dev) < 0) push(allowed, dev);
    }

    // 不同桥成员的 MAC 可能各异, 在进入网桥前按桥的 MAC 判断是否送往路由器.
    let localFrame = "meta pkttype host";
    if (length(wired) && bridgeMAC != null) {
        if (type(bridgeMAC) !== "string" || length(bridgeMAC) !== 17 ||
            !match(bridgeMAC, /^[0-9a-fA-F][02468aAcCeE](:[0-9a-fA-F]{2}){5}$/) ||
            bridgeMAC === "00:00:00:00:00:00") exit(1);
        localFrame = "ether daddr " + bridgeMAC;
    }

    let result = "destroy table inet capybara_wire\ntable inet capybara_wire {\n chain cb_access_v1 { }\n";
    let chain = "inet fw4 capybara_access";
    let rules = "flush chain " + chain + "\n", add = "add rule " + chain + " iifname ";
    if (index(wired, lan) >= 0) {
        if (length(wired) !== 1) exit(1);
        // 单独的物理 LAN 可在 input 直接识别.
        rules += add + '"' + lan + '" accept comment "cb-wired"\n';
    } else if (length(wired)) {
        // 同桥的有线和无线进入 input 后共用一个接口名. 在有线成员入口保留来源位.
        let marked = "meta mark & 0x40000000 != 0";
        let clear = "meta mark set meta mark & 0xbfffffff";
        let targets = "{ " + join(", ", tcp) + " }", matchTCP = "tcp dport " + targets;
        for (let i = 0; i < length(wired); i++) {
            result += sprintf(" chain ingress_%d {\n  type filter hook ingress device \"%s\" priority -300; policy accept;\n", i, wired[i]);
            result += "  " + localFrame + " " + matchTCP + " meta mark set meta mark | 0x40000000\n }\n";
        }
        // 在策略路由前归还转发包的来源位. 目的地址转换后重新判断本机流量.
        for (let priority in [-450, -90]) {
            result += sprintf(" chain cleanup_%d {\n  type filter hook prerouting priority %d; policy accept;\n", -priority, priority);
            let original = priority == -450 ? matchTCP : "meta l4proto tcp ct original proto-dst " + targets;
            result += '  iifname "' + lan + '" ' + marked + " " + original + " fib daddr type != local " + clear + "\n }\n";
        }
        rules += add + '"' + lan + '" ' + marked + " " + clear + ' accept comment "cb-wired"\n';
        // 同桥 WiFi 与有线共用 iifname. 未命中有线标记的流量交还 fw4,
        // 继续执行原 input 链上的拒绝规则、连接跟踪和 LAN 区域策略.
        if (inheritLAN === true && !match(lan, /^br-cbw[0-9a-f]{8}$/))
            rules += add + '"' + lan + '" return comment "cb-lan-inherit"\n';
    }
    for (let dev in allowed)
        rules += add + '"' + dev + '" meta nfproto ipv4 accept comment "cb-wifi-' + dev + '"\n';
    return result + "}\n" + rules + "add rule " + chain + ' drop comment "cb-deny-v2"\n';
}
// 只读取已提交的配置. 入口名单由系统网桥和管理页开关共同决定.
for (let pkg in ["network", "firewall"])
    if (!cfg.load("/etc/config/" + pkg)) exit(1);
let lan = cfg.get("network", "lan", "device");
if (!lan || !match(lan, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/)) exit(1);
let wan = {}, wired = [], wifi = [], bridge = false, lanZone = false, mixed = false;
function list(value) {
    return type(value) === "array" ? value : split(value || "", /[ \t]+/);
}
cfg.foreach("firewall", "zone", function(zone) {
    if (zone.name === "lan" && (index(list(zone.network), "lan") >= 0 ||
        index(list(zone.device), lan) >= 0)) lanZone = true;
    if (zone.name !== "wan" && zone.name !== "wan6") return;
    for (let dev in list(zone.device)) wan[dev] = true;
    for (let name in list(zone.network)) {
        let dev = cfg.get("network", name, "device");
        if (dev) wan[dev] = true;
    }
});
function ethernet(dev) {
    // 只有实际接入网桥的静态以太网口可获得有线标记.
    if (!match(dev, /^(lan[0-9]*|eth[0-9]+|en[a-z0-9]+)(\.[0-9]+)?$/) || wan[dev]) return false;
    let base = "/sys/class/net/" + dev;
    if (trim(fs.readfile(base + "/type") || "") !== "1" || fs.stat(base + "/phy80211") ||
        fs.stat(base + "/wireless") || fs.stat(base + "/bridge")) return false;
    return true;
}
cfg.foreach("network", "device", function(s) {
    if (s.name !== lan || s.type !== "bridge") return;
    bridge = true;
    for (let dev in list(s.ports)) {
        if (wan[dev]) mixed = true;
        if (ethernet(dev) && fs.stat("/sys/class/net/" + lan + "/brif/" + dev)) push(wired,dev);
    }
});
if (!bridge && ethernet(lan)) push(wired,lan);
if (wan[lan]) wired = [];

// 同时核对静态端口和实际桥成员, 仅由明确属于 LAN 的网桥继承原规则.
let inheritLAN = bridge && lanZone && !mixed && length(wired) > 0;
for (let dev in keys(wan))
    if (match(dev, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/) &&
        fs.stat("/sys/class/net/" + lan + "/brif/" + dev)) inheritLAN = false;

cfg.foreach("network", "interface", function(s) {
    let name = s[".name"], dev = "br-" + name;
    if (!match(name, /^cbw[0-9a-f]{8}$/) || wan[dev]) return;
    let p = wifiPolicy(name);
    let rule = cfg.get_all("firewall", name + "_admin");
    if (p?.admin && rule[".type"] === "rule" && rule.proto === "tcp" && rule.family === "ipv4" &&
        index(["0","off","false","no"], lc(rule.enabled || "1")) < 0)
        push(wifi, dev);
});
let input = fs.readfile("/etc/capybara-access-input.nft") || "";
let header = match(input, /^tcp dport \{ 80, 443(, ([0-9]{1,5}))? \} jump capybara_access comment "capybara-access-v1"\n$/);
if (!header) exit(1);
let management = [80,443];
if (header[2]) push(management,int(header[2]));

function query(cmd) {
    let p = fs.popen(cmd, "r");
    if (!p) exit(1);
    let table = p.read("all") || "";
    return p.close() === 0 ? table : null;
}
// 系统启动时接口事件可能先于 fw4 到达. 下一次 fw4 重载会重建放行名单.
let inputChain = query("/usr/sbin/nft -n list chain inet fw4 input 2>/dev/null");
if (!inputChain || index(inputChain, 'jump capybara_access comment "capybara-access-v1"') < 0) exit(0);
let previous = query("/usr/sbin/nft -n list table inet capybara_wire 2>/dev/null");
if (previous == null) {
    let tables = query("/usr/sbin/nft list tables inet");
    if (tables == null || index(tables, "table inet capybara_wire\n") >= 0) exit(1);
} else if (index(previous, "chain cb_access_v1 ") < 0) exit(1);
let mac = bridge ? trim(fs.readfile("/sys/class/net/" + lan + "/address") || "") : null;
let batch = accessRules(lan, wired, wifi, management, mac, inheritLAN);
let apply = fs.popen(checkOnly ? "/usr/sbin/nft -c -f -" : "/usr/sbin/nft -f -", "w");
if (!apply || apply.write(batch) !== length(batch) || apply.close() !== 0) exit(1);

CAPYBARA_ACCESS
) || logger -t capybara-access 'Failed to apply management access'
