// 只读取已提交的配置. 入口名单由系统网桥和管理页开关共同决定.
for (let pkg in ["network", "firewall"])
    if (!cfg.load("/etc/config/" + pkg)) exit(1);
let lan = cfg.get("network", "lan", "device");
if (!lan || !match(lan, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/)) exit(1);
let wan = {}, wired = [], wifi = [], limits = {}, bridge = false, lanZone = false, mixed = false;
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

let input = fs.readfile("/etc/capybara-access-input.nft") || "";
let header = match(input, /^tcp dport \{ 80, 443(, ([0-9]{1,5}))? \} jump capybara_access comment "capybara-access-v1"\n$/);
if (!header) exit(1);
let management = [80,443];
if (header[2]) push(management,int(header[2]));
let instances = sshInstances(cfg), ssh = {};
cfg.foreach("network", "interface", function(s) {
    let name = s[".name"], dev = "br-" + name;
    if (!match(name, /^cbw[0-9a-f]{8}$/) || wan[dev]) return;
    let p = wifiPolicy(name);
    // 限速覆盖独立网桥上的全部终端, 与能否登录管理页分开处理.
    if (p?.limit && dev !== lan && index(wired, dev) < 0) limits[name] = p.limit;
    if (dev !== lan && index(wired, dev) < 0 && managedSSH(cfg, name, p, management))
        ssh[dev] = sshTargets(instances, name);
    let rule = cfg.get_all("firewall", name + "_admin");
    if (p?.admin && rule[".type"] === "rule" && rule.proto === "tcp" && rule.family === "ipv4" &&
        index(["0","off","false","no"], lc(rule.enabled || "1")) < 0)
        push(wifi, dev);
});

function query(cmd) {
    let p = fs.popen(cmd, "r");
    if (!p) exit(1);
    let table = p.read("all") || "";
    return p.close() === 0 ? table : null;
}
// 系统启动时接口事件可能先于 fw4 到达. 下一次 fw4 重载会重建放行名单.
let inputChain = query("/usr/sbin/nft -n list chain inet fw4 input 2>/dev/null");
if (!inputChain || index(inputChain, 'jump capybara_access comment "capybara-access-v1"') < 0) exit(0);
let installed = index(inputChain, sshEntry) >= 0;
// fw4 重载会清空规则, 可能留下空链. 保留有其它用途的同名链.
if (!installed) {
    let existing = query("/usr/sbin/nft -n list chain inet fw4 capybara_ssh 2>/dev/null");
    if (existing && !match(existing, /chain capybara_ssh \{[ \t\r\n]*\}/)) exit(1);
}
let previous = query("/usr/sbin/nft -n list table inet capybara_wire 2>/dev/null");
if (previous == null) {
    let tables = query("/usr/sbin/nft list tables inet");
    if (tables == null || index(tables, "table inet capybara_wire\n") >= 0) exit(1);
} else if (index(previous, "chain cb_access_v1 ") < 0) exit(1);
let mac = bridge ? trim(fs.readfile("/sys/class/net/" + lan + "/address") || "") : null;
function applyRules(rates) {
    let batch = accessRules(lan, wired, wifi, management, mac, inheritLAN, rates) + sshRules(ssh, installed);
    let apply = fs.popen(checkOnly ? "/usr/sbin/nft -c -f -" : "/usr/sbin/nft -f -", "w");
    if (!apply) return false;
    let written = apply.write(batch);
    return apply.close() === 0 && written === length(batch);
}
if (!applyRules(limits)) {
    // fw4 刚重载时仅有默认拒绝规则. 若内核暂时无法加载限速, 优先恢复管理入口并报告故障.
    if (!checkOnly && length(limits)) {
        let current = query("/usr/sbin/nft -n list chain inet fw4 capybara_access 2>/dev/null");
        if (!current || index(current, 'drop comment "cb-deny-v4"') < 0) applyRules({});
    }
    exit(1);
}
