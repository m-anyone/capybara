package openwrt

// 绝对路径读取正式配置. 接口列表仅输出 AP 的展示字段.
const wifiCursor = `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let path = "/etc/config/wireless", source = fs.readfile(path);
let radios = [], networks = [], devices = {}, interfaces = [];
` + wifiPolicyCode + `
let policiesLoaded = false;
function policy(name) {
    if (!name || !match(name, /^cbw[0-9a-f]{8}$/)) return null;
    if (!policiesLoaded) {
        if (!cfg.load("/etc/config/network") || !cfg.load("/etc/config/firewall")) exit(1);
        policiesLoaded = true;
    }
    return wifiPolicy(name);
}
function disabled(s) {
    return index(["1", "on", "true", "yes"], lc(s.disabled || "")) >= 0;
}
function inactive(s) {
    return disabled(s) || devices[s.device]?.disabled === true;
}
function network(s) {
    return type(s.network) == "array" ? (length(s.network) == 1 ? s.network[0] : "") : s.network;
}
function managed(s) {
    return index(["lan", "cb_local"], network(s)) >= 0 || policy(network(s)) != null;
}
// 检查其它 AP, 站点和 VLAN 配置, 同时覆盖列表和空格分隔的 network.
function referenced(cursor, name, group) {
    let used = false;
    cursor.foreach("wireless", null, function(s) {
        if (!s.network || length(filter(group, member => member[".name"] === s[".name"]))) return;
        let names = type(s.network) === "array" ? s.network : [s.network];
        for (let value in names)
            if (index(split(value, /[ \t]+/), name) >= 0) used = true;
    });
    return used;
}
function dual(a, b) {
    let first = devices[a]?.band, second = devices[b]?.band;
    return (first === "2g" && second === "5g") || (first === "5g" && second === "2g");
}
// 只复制可直接复用密钥的普通 AP. 自定义隔离、认证、VLAN 等设置交给原配置管理.
function simple(s) {
    let radio = devices[s.device];
    if (!radio || !managed(s) ||
        index(["2g", "5g"], radio.band) < 0 ||
        index(["psk2", "sae-mixed", "sae"], s.encryption) < 0 ||
        type(s.key) != "string" || !match(s.key, /^[ -~]{8,63}$/)) return false;
    let allowed = ["device","mode","network","ssid","encryption","key","ieee80211w","disabled","capybara_group"];
    for (let key, value in s)
        if (substr(key, 0, 1) !== "." && index(allowed, key) < 0) return false;
    return true;
}
function groupSignature(s, off) {
    return sprintf("%J", [s.capybara_group, s.ssid, s.key, s.encryption, network(s), s.ieee80211w, off]);
}
let groups = {}, candidates = {}, byID = {};
if (source != null) {
    if (!cfg.load(path)) exit(1);
    cfg.foreach("wireless", "wifi-device", function(s) {
        let id = s[".name"];
        let band = s.band || (s.hwmode == "11a" ? "5g" : (s.hwmode == "11g" ? "2g" : ""));
        devices[id] = { id, band, disabled: disabled(s) };
        push(radios, devices[id]);
    });
    cfg.foreach("wireless", "wifi-iface", function(s) { push(interfaces, s); });
    for (let s in interfaces) {
        if (s.mode !== "ap" || !simple(s)) continue;
        // 双频热点停用后仍按同一组展示. 状态不同的接口各自管理, 密钥仅在路由器内比较.
        let signature = groupSignature(s, inactive(s));
        if (!candidates[signature]) candidates[signature] = [];
        push(candidates[signature], s);
        byID[s[".name"]] = candidates[signature];
    }
} else if (fs.lstat(path)) exit(1);
let consumed = {};
for (let s in interfaces) {
    let id = s[".name"], radio = s.device || "";
    if (s.mode !== "ap" || consumed[id]) continue;
    let peers = byID[id], owner = policy(network(s));
    let entry = {
        id, radio, ssid: s.ssid || "", encryption: s.encryption || "none",
        disabled: inactive(s),
        internet: owner ? owner.internet : network(s) !== "cb_local",
        lan: owner ? owner.lan : false, admin: owner ? owner.admin : false,
        canToggle: managed(s),
        canChangeBands: peers != null
    };
    groups[id] = [s];
    if (length(peers) === 2 && dual(radio, peers[1].device)) {
        entry.secondary = peers[1].device;
        consumed[peers[1][".name"]] = true;
        push(groups[id], peers[1]);
    }
    if (owner) {
        entry.gateway = owner.gateway;
        if (referenced(cfg, network(s), groups[id])) {
            entry.canToggle = false;
            entry.canChangeBands = false;
        }
    }
    push(networks, entry);
}
`

const wifiReadCode = wifiCursor + wifiClientsCode + wifiRadioDetailsCode + `
let wireless = wirelessData();
let config = {radios, networks, details:radioDetails(null, wireless)};
addRuntime(config, wireless);
printf("%J", config);
`

const wifiWritePrelude = wifiCursor + `
let req = json(fs.stdin.read("all"));
function done(state) { printf("%J", {state}); exit(0); }
function pending() { return length(uci.cursor().changes("wireless")) > 0; }
function set(id, key, value) {
    if (!cfg.set("wireless", id, key, value)) exit(1);
}
`

const wifiWriteCode = wifiWritePrelude + `
function newGroupID() {
    let tag = trim(fs.readfile("/proc/sys/kernel/random/uuid") || "");
    if (!tag) exit(1);
    return tag;
}
function remove(s) {
    if (!cfg.delete("wireless", s[".name"])) exit(1);
}
// 射频可能由多个接口共用. 仅在其余接口都已停用时才允许随目标 SSID 开启射频.
function checkRadio(dev, ownID) {
    if (!devices[dev]) done("conflict");
    if (!devices[dev].disabled) return;
    for (let s in interfaces)
        if (s.device === dev && s[".name"] !== ownID && !disabled(s)) done("conflict");
}
let item = req.add || req.delete || req.toggle || req.bands || req.power || req.edit;
if (!item || !devices[item.radio] || pending()) done("conflict");
let group = req.add ? [] : groups[item.id], ap = group ? group[0] : null;
if (!req.add && (!ap || ap.device !== item.radio || ap.ssid !== item.ssid)) done("conflict");
let owner = ap ? policy(network(ap)) : null;
let current = owner ? network(ap) : "", target = req.target;
if ((req.toggle || req.bands) && current && referenced(cfg, current, group)) done("conflict");
// 网段配置分两步执行. 在写入无线前核实原配置、目标权限和网络归属.
function verifyTarget() {
    if (req.check) {
        printf("%J", {state:"checked", current, before:b64enc(source), lan:owner ? owner.lan : false, admin:owner ? owner.admin : false});
        exit(0);
    }
    if (!req.expect || b64dec(req.expect) !== source || (req.current || "") !== current ||
        (current && current !== target)) done("conflict");
    let p = policy(target), access = req.add || req;
    if (!p || referenced(cfg, target, group) ||
        p.internet !== access.internet || p.lan !== access.lan || p.admin !== access.admin) done("conflict");
}
if (req.delete) {
    // 只为最后一个使用独立网段的热点准备清理记录. 双频接口作为一个整体检查.
    if (current && referenced(cfg, current, group)) current = "";
    if (req.check) {
        printf("%J", {state:"checked", before:b64enc(source), current, zone:current ? owner : null});
        exit(0);
    }
    if (!req.expect || b64dec(req.expect) !== source || (req.current || "") !== current) done("conflict");
    for (let s in group) remove(s);
} else if (req.edit) {
` + wifiEditCode + `
} else if (req.power) {
    // 按目标状态幂等更新. 一次提交双频接口, 停用热点时保持共用射频原状.
    if (inactive(ap) === !item.enabled) done("same");
    // 旧配置中分开展示的同名热点在切换状态后仍各自独立. 已有分组标记的另一频段可恢复合一.
    let peers = byID[item.id] ? candidates[groupSignature(ap, !item.enabled)] : null;
    let pair = length(group) === 1 && length(peers) === 1 && dual(ap.device, peers[0].device);
    if (item.enabled) {
        let members = pair && ap.capybara_group ? [ap, peers[0]] : group;
        if (current && referenced(cfg, current, members)) done("conflict");
        for (let s in group) checkRadio(s.device, s[".name"]);
    }
    if (pair && !ap.capybara_group) set(item.id, "capybara_group", newGroupID());
    for (let s in group) {
        if (item.enabled && devices[s.device].disabled) set(s.device, "disabled", "0");
        set(s[".name"], "disabled", item.enabled ? "0" : "1");
    }
} else if (req.toggle) {
    if (!managed(ap)) done("conflict");
    verifyTarget();
    if (current) done("same");
    for (let s in group) set(s[".name"], "network", target);
} else {
    let wanted = req.radios;
    if (req.add) {
        wanted = [item.radio];
        if (item.secondary) push(wanted, item.secondary);
    } else if (!byID[item.id]) done("conflict");
    if (type(wanted) !== "array" || length(wanted) < 1 || length(wanted) > 2) done("invalid");
    for (let dev in wanted) if (!devices[dev]) done("conflict");
    if (length(wanted) === 2 && !dual(wanted[0], wanted[1])) done("invalid");
    if (req.bands && index(["2g","5g"], devices[wanted[0]].band) < 0) done("invalid");
    if (req.add && devices[item.radio].band === "6g" && item.encryption !== "sae") done("invalid");

    // 停用状态下允许预配频段, 新增或迁移的接口继承整个热点的状态.
    let off = ap ? inactive(ap) : item.disabled;
    let keep = [], extra = [], missing = [];
    for (let s in group) push(index(wanted, s.device) < 0 ? extra : keep, s);
    for (let dev in wanted) {
        if (length(filter(keep, s => s.device === dev))) continue;
        if (!off) checkRadio(dev, null);
        for (let s in interfaces)
            if (s.device === dev && s.mode === "ap" && s.ssid === item.ssid) done("conflict");
        push(missing, dev);
    }
    if (!length(missing) && !length(extra)) done("same");
    if (req.add) verifyTarget();

    // 原有频段优先保留. 迁移时复用旧段, 扩展至双频时才复制必要的认证字段.
    let tag = ap?.capybara_group;
    if (length(missing) && !tag) {
        tag = newGroupID();
        for (let s in keep) set(s[".name"], "capybara_group", tag);
    }
    for (let dev in missing) {
        let old = shift(extra);
        let id = old ? old[".name"] : cfg.add("wireless", "wifi-iface");
        if (!id) exit(1);
        set(id, "device", dev);
        set(id, "capybara_group", tag);
        if (!old) {
            let values = {
                mode: "ap", network: ap ? network(ap) : target, ssid: item.ssid,
                encryption: ap ? ap.encryption : item.encryption, key: ap ? ap.key : item.password
            };
            if (ap && ap.ieee80211w != null) values.ieee80211w = ap.ieee80211w;
            if (!ap && item.encryption !== "psk2") values.ieee80211w = item.encryption === "sae" ? "2" : "1";
            for (let key, value in values) set(id, key, value);
        }
        if (off) set(id, "disabled", "1");
        else if (devices[dev].disabled) set(dev, "disabled", "0");
    }
    for (let s in extra) remove(s);
}
` + wifiCommitCode

const wifiCommitCode = `
if (pending() || fs.readfile(path) !== source) done("conflict");
if (!cfg.commit("wireless")) exit(1);
// 原始文件只交给服务进程用于失败回滚, 按字节保留匿名段和其它接口配置.
let saved = fs.readfile(path);
if (saved == null) exit(1);
// 仅清理删除后已无其它无线接口引用的独立网段.
if (req.delete && current) {
    let disk = uci.cursor();
    if (!disk.load(path) || referenced(disk, current, [])) current = "";
}
printf("%J", { state:"ok", before:b64enc(source), after:b64enc(saved), current });
`

// 回滚时再次核对正式文件与暂存区. 使用同目录私有临时文件原子替换.
const wifiRollbackCode = `
let fs = require("fs"), uci = require("uci"), path = "/etc/config/wireless";
let snapshot = json(fs.stdin.read("all"));
let old = b64dec(snapshot.before), saved = b64dec(snapshot.after);
function unchanged() {
    return !length(uci.cursor().changes("wireless")) && fs.readfile(path) === saved;
}
if (!old || !saved || !unchanged()) exit(1);
let tmp = path + ".capybara-rollback";
let f = fs.open(tmp, "wx", 384);
if (!f) exit(1);
let n = f.write(old);
f.close();
if (n !== length(old) || fs.readfile(tmp) !== old || !unchanged() || !fs.rename(tmp, path)) {
    fs.unlink(tmp);
    exit(1);
}
`
