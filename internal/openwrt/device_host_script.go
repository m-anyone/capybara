package openwrt

// 列表和编辑器按相同规则识别 DHCP host. 单次遍历同时处理 LuCI 的 list mac 和旧版 option mac.
const deviceHostHelpers = `
let deviceHostnameMarker = "device-hostname-v1";
let deviceIPMarker = "device-ip-v1";
// 仅当本次清空的是卡皮巴拉所建匿名段的最后一个选项时才删除整个段.
function ownsHostField(s, mac, field) {
    if (!s[".anonymous"] || s.mac !== mac || index([deviceHostnameMarker, deviceIPMarker], s.capybara) < 0)
        return false;
    for (let key in keys(s))
        if (substr(key, 0, 1) !== "." && index(["mac",field,"capybara"], key) < 0) return false;
    return true;
}
function wildcardHostMatches(pattern, target) {
    let parts = split(pattern, ":"), bytes = split(target, ":");
    if (length(parts) !== 6) return false;
    for (let i, part in parts)
        if (part !== "*" && part !== bytes[i]) return false;
    return true;
}
function deviceHostRecords(config, target) {
    let records = {}, unsupported = {kind:"unsupported", hostname:""}, wildcards = [];
    config.foreach("dhcp", "host", function(s) {
        if (!s.mac) return;
        let value = type(s.mac) == "array" ? join(" ", s.mac) : s.mac;
        let macs = split(lc(trim(value)), /[ ,\t]+/);
        for (let raw in macs) {
            let mac = replace(raw, /-/g, ":");
            // 通配规则可能覆盖多个设备. 编辑前单独核对它是否匹配目标 MAC.
            if (index(mac, "*") >= 0) {
                if (!target) push(wildcards, mac);
                else if (wildcardHostMatches(mac, target)) records[target] = unsupported;
                continue;
            }
            if (!match(mac, /^([a-f0-9]{2}:){5}[a-f0-9]{2}$/) || (target && mac !== target)) continue;
            if (records[mac] || length(macs) !== 1 || s.instance || s.match_tag ||
                s.ip === "ignore" || (s.enable != null && !match(s.enable, /^(1|true|yes|on)$/i)) ||
                (s.name != null && type(s.name) !== "string")) {
                records[mac] = unsupported;
                continue;
            }
            let managed = ownsHostField(s, mac, "name");
            records[mac] = managed && !s.name ? unsupported :
                {kind:managed ? "managed" : "existing", hostname:s.name || "", ip:s.ip, id:s[".name"]};
        }
    });
    // 清理和单台设备编辑使用同一归属判断. 列表仍可展示有明确 MAC 的记录.
    for (let pattern in wildcards)
        for (let mac, record in records)
            if (wildcardHostMatches(pattern, mac)) record.ambiguous = true;
    return records;
}
`

// 读写均核对正式配置与 LuCI 暂存, 原子提交之前再次检查文件及当前设备的字段.
const deviceHostStart = deviceHostHelpers + `
let fs = require("fs"), uci = require("uci");
let req = json(fs.stdin.read("all")), mac = req.mac, next = req.next;
let path = "/etc/config/dhcp", source = fs.readfile(path);
`
const deviceHostCheck = `
function pending() { return length(uci.cursor().changes("dhcp")) > 0; }
if (pending()) reply("pending");
let config = uci.cursor(), current = read(config);
if (!req.expected) reply("ok", current);
if (!same(current, req.expected)) reply("changed", current);
if (same(current, next)) reply("ok", current);
`
const deviceHostCommit = `
if (pending()) reply("pending");
if (source == null || fs.readfile(path) !== source || !config.commit("dhcp")) exit(1);
// 提交后出现新的暂存配置时, 交给上层回读并保留恢复记录.
if (pending()) exit(1);
let saved = read(uci.cursor());
reply(same(saved, next) ? "ok" : "changed", saved);
`
