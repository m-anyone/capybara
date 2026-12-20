package openwrt

// 以无线接口的实际引用为准. 新增在写入无线前中断, 或删除在移除无线后中断,
// 都只需回收本次操作留下的独立网段. 每轮恢复均从正式 UCI 重新核对进度.
const wifiReconcileCode = `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let req = json(fs.stdin.read("all")), name = req.name, bridge = "br-" + name;
function done(state) { printf("%J", {state}); exit(0); }
if (!match(name, /^cbw[0-9a-f]{8}$/) || !req.zone?.gateway ||
    (req.action !== "add" && req.action !== "delete")) done("conflict");
` + wifiZoneSpec + `
let original = {}, packages = ["wireless", "network", "dhcp", "firewall"];
function read(pkg) {
    let path = "/etc/config/" + pkg;
    if (length(uci.cursor().changes(pkg))) done("conflict");
    let data = fs.readfile(path);
    if (data == null) exit(1);
    return data;
}
function verify() {
    for (let pkg in packages)
        if (read(pkg) !== original[pkg]) done("conflict");
}
for (let pkg in packages) {
    original[pkg] = read(pkg);
    if (!cfg.load("/etc/config/" + pkg)) exit(1);
}

// 仅单独接入该网段的 AP 表示已完成新增或尚未提交删除. 站点、VLAN、共享接口
// 以及引用网桥或逻辑接口的其它配置均交给用户处理.
function references(value) {
    if (value == null) return false;
    for (let item in type(value) === "array" ? value : [value])
        for (let token in split(item, /[ \t]+/))
            if (token === name || token === "@" + name || token === bridge ||
                index(token, bridge + ":") === 0 || index(token, bridge + ".") === 0)
                return true;
    return false;
}
let retained = false;
cfg.foreach("wireless", null, function(s) {
    // WDS 和动态 VLAN 可直接指向网桥. 仅检查与网络绑定有关的字段.
    for (let key in ["device", "interface", "ifname", "bridge", "wds_bridge", "vlan_bridge", "vlan_tagged_interface"])
        if (references(s[key])) done("conflict");
    if (!references(s.network)) return;
    if (s[".type"] !== "wifi-iface" || s.mode !== "ap" ||
        (s.network !== name && !(length(s.network) === 1 && s.network[0] === name)))
        done("conflict");
    retained = true;
});
let expected = sections(name, req.zone), changed = [];
if (!req.zone.limit && cfg.get_all("firewall", name + "_limit")) done("conflict");
for (let pkg, specs in expected) {
    cfg.foreach(pkg, null, function(s) {
        if (specs[s[".name"]]) return;
        for (let key, value in s)
            if (substr(key, 0, 1) !== "." && references(value)) done("conflict");
    });
    let dirty = false;
    for (let id, spec in specs) {
        let s = cfg.get_all(pkg, id);
        if (!s && !retained) continue;
        if (!sameSection(s, spec)) done("conflict");
        if (!retained) {
            if (!cfg.delete(pkg, id)) exit(1);
            dirty = true;
        }
    }
    if (dirty) push(changed, pkg);
}

// 先完成全部受管段检查, 再逐包提交. 每步都核对 LuCI 暂存和磁盘内容,
// 已完成的包重新读回确认, 下次恢复可跳过已经删除的段.
for (let pkg in changed) {
    verify();
    if (!cfg.commit(pkg)) exit(1);
    original[pkg] = read(pkg);
    let disk = uci.cursor();
    if (!disk.load("/etc/config/" + pkg)) exit(1);
    for (let id in keys(expected[pkg]))
        if (disk.get_all(pkg, id)) done("conflict");
}
verify();
done(retained ? "retained" : "removed");
`
