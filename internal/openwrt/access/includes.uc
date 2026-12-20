// 固定的三个 include 和受管网段的管理端口在同一次 firewall 提交中更新.
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let path = "/etc/config/firewall", original = fs.readfile(path);
let req = json(fs.stdin.read("all")), added = [], previous = {}, changed = false;
if (!original || !cfg.load(path)) exit(1);
let specs = {
    capybara_access_table: {type:"nftables", position:"table-prepend", path:"/etc/capybara-access-table.nft"},
    capybara_access_input: {type:"nftables", position:"chain-prepend", chain:"input", path:"/etc/capybara-access-input.nft"},
    capybara_access_hook: {type:"script", fw4_compatible:"1", path:"/etc/hotplug.d/iface/94-capybara-access"}
};
cfg.foreach("firewall", "include", function(s) {
    for (let id, spec in specs) if (s.path === spec.path && id !== s[".name"]) exit(1);
});
for (let id, spec in specs) {
    let old = cfg.get_all("firewall", id);
    if (old) {
        if (old[".type"] !== "include") exit(1);
        for (let key,value in spec) if (old[key] !== value) exit(1);
        for (let key,value in old) if (substr(key,0,1) !== "." && !(key in spec)) exit(1);
        if (req.undo && index(req.undo.added,id) >= 0) {
            if (!cfg.delete("firewall",id)) exit(1);
            changed = true;
        }
    } else if (!req.undo) {
        if (!cfg.set("firewall",id,"include")) exit(1);
        for (let key,value in spec) if (!cfg.set("firewall",id,key,value)) exit(1);
        push(added,id);
        changed = true;
    }
}
// 仅同步完整匹配独立 WiFi 模板的网桥, 接口, 区域和管理规则.
function validPorts(value) {
    if (value === "80 443") return true;
    if (type(value) !== "string") return false;
    let m = match(value, /^80 443 ([1-9][0-9]{0,4})$/);
    return m && int(m[1]) <= 65535 && m[1] !== "80" && m[1] !== "443";
}
let networkPath = "/etc/config/network", network = fs.readfile(networkPath);
if (!validPorts(req.ports) || !network || !cfg.load(networkPath)) exit(1);
cfg.foreach("firewall", "zone", function(zone) {
    let name = zone[".name"], id = name + "_admin", bridge = name + "_bridge";
    if (!match(name, /^cbw[0-9a-f]{8}$/)) return;
    let rule = cfg.get_all("firewall", id), net = cfg.get_all("network", name);
    if (!net?.ipaddr || !validPorts(rule?.dest_port)) return;
    if (req.undo) {
        // 回滚时逐项确认当前权限和端口仍为本次写入的值.
        let old = req.undo.previous[name];
        if (!old || rule.dest_port !== req.ports || rule.target !== old.target || !validPorts(old.ports)) return;
    } else if (rule.dest_port === req.ports) return;
    let spec = sections(name, {gateway:net.ipaddr, admin:rule.target === "ACCEPT", ports:rule.dest_port});
    if (!sameSection(net, spec.network[name]) ||
        !sameSection(cfg.get_all("network", bridge), spec.network[bridge]) ||
        !sameSection(zone, spec.firewall[name]) || !sameSection(rule, spec.firewall[id])) return;
    previous[name] = {ports:rule.dest_port, target:rule.target};
});
for (let name in keys(previous)) {
    let ports = req.undo ? req.undo.previous[name].ports : req.ports;
    if (!cfg.set("firewall", name + "_admin", "dest_port", ports)) exit(1);
    changed = true;
}
if (length(previous) && (length(uci.cursor().changes("network")) || fs.readfile(networkPath) !== network)) exit(1);
// 升级试运行要求旧版登记完整且配置稳定. 当次所有拟议改动都保留在内存中.
if (req.check && (changed || length(uci.cursor().changes("firewall")) || fs.readfile(path) !== original)) exit(1);
if (changed && (length(uci.cursor().changes("firewall")) || fs.readfile(path) !== original ||
    !cfg.commit("firewall"))) exit(1);
printf("%J", {added, previous});
