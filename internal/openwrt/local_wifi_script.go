package openwrt

// 每个逻辑 WiFi 独占网桥, DHCP 地址池和 fw4 区域. 出口逐个放行, 其余转发统一拒绝.
const wifiZoneSpec = `
function sections(name, settings) {
    let bridge = "br-" + name, result = { network: {}, dhcp: {}, firewall: {} };
    if (!settings) return result;
    let fw = result.firewall;
    result.network[name + "_bridge"] = ["device", {type:"bridge", name:bridge, bridge_empty:"1"}];
    result.network[name] = ["interface", {
        device:bridge, proto:"static", ipaddr:settings.gateway, netmask:"255.255.255.0"
    }];
    result.dhcp[name] = ["dhcp", {interface:name, start:"100", limit:"150", leasetime:"12h"}];
    fw[name] = ["zone", {name, network:[name], device:[bridge],
        input:"REJECT", output:"ACCEPT", forward:"REJECT"}];
    function rule(key, fields) {
        let id = name + "_" + key;
        fw[id] = ["rule", {name:id, ...fields}];
    }
    rule("dhcp", {src:name, proto:"udp", dest_port:"67", family:"ipv4", target:"ACCEPT"});
    rule("dns", {src:name, proto:"tcp udp", dest_port:"53", family:"ipv4", target:"ACCEPT"});
    let lan = settings.lan ? "ACCEPT" : "REJECT";
    rule("admin", {src:name, proto:"tcp", dest_port:settings.ports || "80 443 8080", family:"ipv4", target:settings.admin ? "ACCEPT" : "REJECT"});
    rule("wired", {src:"lan", dest:name, proto:"all", target:lan});
    rule("lan", {src:name, dest:"lan", proto:"all", target:lan});
    rule("wan", {src:name, dest:"wan", proto:"all", target:settings.internet ? "ACCEPT" : "REJECT"});
    rule("block", {src:name, dest:"*", proto:"all", target:"REJECT"});
    if (settings.limit?.upload || settings.limit?.download)
        fw[name + "_limit"] = ["capybara_wifi_limit", {
            upload:"" + settings.limit.upload, download:"" + settings.limit.download
        }];
    return result;
}
function has(value, name) {
    for (let item in type(value) === "array" ? value : [value || ""])
        if (index(split(item, /[ \t]+/), name) >= 0) return true;
    return false;
}
function sameSection(s, spec) {
    if (!s || !spec) return !s && !spec;
    if (s[".type"] !== spec[0]) return false;
    for (let key, value in spec[1])
        if (sprintf("%J", value) !== sprintf("%J", s[key])) return false;
    for (let key, value in s)
        if (substr(key, 0, 1) !== "." && !(key in spec[1])) return false;
    return true;
}
`

const localWiFiCode = `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let req = json(fs.stdin.read("all")), name = req.name;
let original = {}, packages = ["firewall", "network", "dhcp", "wireless"];
function conflict() { print('{"state":"conflict"}'); exit(0); }
function pending(pkg) {
    let staged = uci.cursor();
    if (!length(staged.changes(pkg))) return false;
    // 回滚仅读取无线配置. LuCI 有其它无线改动时仍可撤销本次防火墙权限.
    if (!req.undo || pkg !== "wireless") return true;
    if (req.after) return false;
    // 回收新网段前, 同时检查正式配置和 LuCI 暂存引用.
    let used = false;
    if (!staged.load(pkg)) return true;
    staged.foreach(pkg, null, function(s) {
        for (let value in type(s.network) === "array" ? s.network : [s.network || ""])
            if (index(split(value, /[ \t]+/), name) >= 0) used = true;
    });
    return used;
}
if (!match(name, /^cbw[0-9a-f]{8}$/)) conflict();
for (let pkg in packages) {
    let path = "/etc/config/" + pkg;
    original[pkg] = fs.readfile(path);
    if (!original[pkg] || pending(pkg) || !cfg.load(path)) conflict();
}
` + wifiPolicyCode + wifiZoneSpec + `
let existing = wifiPolicy(name), bridge = "br-" + name;
// 同一次核验后若有外部无线编辑, 交由管理员处理.
if (req.wireless && b64dec(req.wireless) !== original.wireless) conflict();
let addresses = [], lan = null, wan = null, aps = [];
cfg.foreach("network", "interface", function(s) {
    for (let ip in type(s.ipaddr) === "array" ? s.ipaddr : [s.ipaddr])
        if (ip) push(addresses, {ip, mask:s.netmask});
    if (s.device === bridge && s[".name"] !== name) conflict();
});
cfg.foreach("network", "device", function(s) {
    if ((s.name === bridge && s[".name"] !== name + "_bridge") || has(s.ports, bridge)) conflict();
});
cfg.foreach("dhcp", "dhcp", function(s) {
    if (s.interface === name && s[".name"] !== name) conflict();
});
cfg.foreach("wireless", null, function(s) {
    if (!req.after && !req.probe && has(s.network, name)) conflict();
    if (s.mode === "ap") push(aps, s.network);
});
cfg.foreach("firewall", "zone", function(s) {
    if (s.name === "lan") lan = s;
    if (s.name === "wan") wan = s;
});
if (req.probe) {
    // 发布创建记录前确认所有目标段均为空, 防止把同名的旧配置认成本次写入.
    if (req.create) {
        let spec = sections(name, {});
        if (cfg.get_all("firewall", name + "_limit")) conflict();
        for (let pkg, entries in spec)
            for (let id in keys(entries)) if (cfg.get_all(pkg, id)) conflict();
        cfg.foreach("wireless", null, function(s) { if (has(s.network, name)) conflict(); });
    }
    printf("%J", {state:"ready", existing, addresses});
    exit(0);
}
// 有线区域仍桥接其它热点时, 放行整个区域会绕过无线隔离. 先将这些热点迁至独立网段.
function hasAP(zone) {
    for (let net in type(zone.network) === "array" ? zone.network : split(zone.network || "", " "))
        for (let links in aps) if (has(links, net)) return true;
    return false;
}
if (req.after && !req.undo) {
    if (!lan || !has(lan.network, "lan") || !wan) conflict();
    if (req.after.lan && hasAP(lan)) { print('{"state":"shared"}'); exit(0); }
    if (req.after.internet && hasAP(wan)) conflict();
    if (!req.before && fs.lstat("/sys/class/net/" + bridge)) conflict();
}
let old = sections(name, req.before), next = sections(name, req.after);
cfg.foreach("firewall", null, function(s) {
    let id = s[".name"];
    if (old.firewall[id] || next.firewall[id]) return;
    if (s.name === name || s.src === name || s.dest === name ||
        has(s.network, name) || has(s.device, bridge)) conflict();
});
// 正向仅改写完整匹配的受管段. 回滚也接受已部分恢复的段, 保护并发外部编辑.
let changed = [];
for (let pkg in old) {
    // 限速段随首次限速和取消限速增删. 每次都核对保留的段名, 保护外部同名配置.
    let names = { ...old[pkg], ...next[pkg] }, dirty = false;
    if (pkg === "firewall") names[name + "_limit"] = true;
    for (let id in keys(names)) {
        let s = cfg.get_all(pkg, id);
        if (!sameSection(s, old[pkg][id]) && !(req.undo && sameSection(s, next[pkg][id]))) conflict();
        if (sameSection(s, next[pkg][id])) continue;
        dirty = true;
        if (!next[pkg][id]) {
            if (!cfg.delete(pkg, id)) exit(1);
        } else {
            let entry = next[pkg][id];
            if (!s && !cfg.set(pkg, id, entry[0])) exit(1);
            for (let key, value in entry[1])
                if (!cfg.set(pkg, id, key, value)) exit(1);
        }
    }
    if (dirty) push(changed, pkg);
}
for (let pkg in packages)
    if (pending(pkg) || fs.readfile("/etc/config/" + pkg) !== original[pkg]) conflict();
if (req.validate) { print('{"state":"applied"}'); exit(0); }
for (let pkg in changed) if (!cfg.commit(pkg)) exit(1);
printf("%J", {state:"applied"});
`
