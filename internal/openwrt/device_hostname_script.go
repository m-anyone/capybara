package openwrt

// 列表和编辑器按相同规则识别 DHCP host. 单次遍历同时处理 LuCI 的 list mac 和旧版 option mac.
const deviceHostnameHelpers = `
let deviceHostnameMarker = "device-hostname-v1";
function deviceHostnameRecords(config, target) {
    let records = {}, unsupported = {kind:"unsupported", hostname:""};
    config.foreach("dhcp", "host", function(s) {
        if (!s.mac) return;
        let value = type(s.mac) == "array" ? join(" ", s.mac) : s.mac;
        let macs = split(lc(trim(value)), /[ ,\t]+/);
        for (let raw in macs) {
            let mac = replace(raw, /-/g, ":");
            // 通配规则可能覆盖多个设备. 编辑前单独核对它是否匹配目标 MAC.
            if (target && index(mac, "*") >= 0) {
                let parts = split(mac, ":"), bytes = split(target, ":");
                let matches = length(parts) === 6;
                for (let i, part in parts)
                    if (part !== "*" && part !== bytes[i]) matches = false;
                if (matches) records[target] = unsupported;
                continue;
            }
            if (!match(mac, /^([a-f0-9]{2}:){5}[a-f0-9]{2}$/) || (target && mac !== target)) continue;
            if (records[mac] || length(macs) !== 1 || s.instance || s.match_tag ||
                s.ip === "ignore" || (s.enable != null && !match(s.enable, /^(1|true|yes|on)$/i)) ||
                (s.name != null && type(s.name) !== "string")) {
                records[mac] = unsupported;
                continue;
            }
            // 管理员添加了地址或其它选项时, 该段按现有租约处理, 清空时只移除 name.
            let managed = s[".anonymous"] && s.capybara === deviceHostnameMarker && s.mac === mac;
            if (managed) {
                for (let key in keys(s))
                    if (substr(key, 0, 1) !== "." && index(["mac","name","capybara"], key) < 0)
                        managed = false;
            }
            records[mac] = managed && !s.name ? unsupported :
                {kind:managed ? "managed" : "existing", hostname:s.name || "", id:s[".name"]};
        }
    });
    return records;
}
`

// 版本只覆盖当前 MAC 的名称和托管方式. 提交前另行检查读入的文件, 保护脚本执行期间的外部编辑.
const deviceHostnameCode = deviceHostnameHelpers + reservedHostNames + `
let fs = require("fs"), uci = require("uci");
let req = json(fs.stdin.read("all")), mac = req.mac, next = req.next;
let path = "/etc/config/dhcp", source = fs.readfile(path);
function reply(state, row) {
    let record = row ? {kind:row.kind, hostname:row.hostname} : null;
    printf("%J", {state, record});
    exit(0);
}
function read(config) {
    if (!config.load(path)) exit(1);
    let row = deviceHostnameRecords(config, mac)[mac] || {kind:"absent", hostname:""};
    if (row.kind === "unsupported") reply("unsupported");
    return row;
}
function same(a, b) {
    return a.kind === b.kind && a.hostname === b.hostname;
}
function pending() { return length(uci.cursor().changes("dhcp")) > 0; }
if (pending()) reply("pending");
let config = uci.cursor(), current = read(config);
if (!req.expected) reply("ok", current);
if (!same(current, req.expected)) reply("changed", current);
if (same(current, next)) reply("ok", current);
let id = current.id;
if (next.hostname) {
    let names = reservedHostNames(config, [id]), name = lc(next.hostname);
    let router = lc(trim(fs.readfile("/proc/sys/kernel/hostname") || ""));
    if (names.reserved[name] || name === router) reply("conflict");
    for (let suffix in names.domains)
        if (names.reserved[name + "." + suffix] || name + "." + suffix === router) reply("conflict");
}
if (current.kind === "absent") {
    // 新增记录只指定 MAC 和名称, 地址继续由 DHCP 动态分配.
    if (next.kind !== "managed" || !next.hostname) exit(1);
    id = config.add("dhcp", "host");
    if (!id || !config.set("dhcp", id, "capybara", deviceHostnameMarker) ||
        !config.set("dhcp", id, "mac", mac)) exit(1);
} else if (next.kind !== current.kind && !(current.kind === "managed" && next.kind === "absent")) exit(1);
if (next.hostname) {
    if (next.kind === "absent" || !config.set("dhcp", id, "name", next.hostname)) exit(1);
} else if (next.kind === "absent") {
    if (!config.delete("dhcp", id)) exit(1);
} else if (next.kind !== "existing" || !config.delete("dhcp", id, "name")) exit(1);
if (pending()) reply("pending");
if (source == null || fs.readfile(path) !== source || !config.commit("dhcp")) exit(1);
// 提交后出现新的暂存配置时, 交给上层回读并保留恢复记录.
if (pending()) exit(1);
let saved = read(uci.cursor());
reply(same(saved, next) ? "ok" : "changed", saved);
`
