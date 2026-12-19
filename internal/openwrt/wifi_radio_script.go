package openwrt

// iwinfo 返回的完整信息含网络标识等无关字段. 只取网卡配置、信道限制和实际运行值.
const wifiRadioDetailsCode = `
function radioDetails(only) {
    let details = {}, bus = null, status = {};
    if (!length(radios)) return details;
    try {
        bus = require("ubus").connect(null, 1);
        if (bus) status = bus.call("network.wireless", "status", {}) || {};
    } catch (e) {}
    for (let r in radios) {
        if (only && r.id !== only) continue;
        let u = cfg.get_all("wireless", r.id);
        if (!u || (u.type && u.type !== "mac80211")) continue;
        // UCI 也接受 0 表示自动信道. 其它参数修改时保留它的原始写法.
        if (type(u.channel || "") !== "string" || type(u.htmode || "") !== "string" ||
            type(u.txpower || "") !== "string" || type(u.country || "") !== "string") continue;
        let d = {
            channel: u.channel === "0" ? "auto" : (u.channel || ""), htmode: u.htmode || "",
            txpower: u.txpower || "", country: u.country || ""
        };
        details[r.id] = d;
        if (!bus) continue;
        try {
            let name = null, state = status[r.id];
            for (let iface in state?.interfaces || [])
                if (iface.ifname) { name = iface.ifname; break; }
            // 活动接口提供实际工作值, 停用或未绑定接口时按 UCI 设备名查询能力.
            let arg = { device: name || r.id };
            let info = bus.call("iwinfo", "info", arg);
            if (info) {
                d.htmodes = map(info.htmodes || [], m => uc(m));
                if (length(info.hwmodes || [])) push(d.htmodes, "NOHT");
                if (name && state.up && !r.disabled) {
                    d.currentChannel = info.channel;
                    d.currentMode = info.htmode;
                    if (type(info.txpower) === "int") d.currentPower = info.txpower + (info.txpower_offset || 0);
                }
            }
            d.frequencies = map(bus.call("iwinfo", "freqlist", arg)?.results || [], f => ({
                channel: f.channel, mhz: f.mhz, restricted: !!f.restricted,
                flags: map(f.flags || [], flag => lc(flag))
            }));
            d.powers = map(bus.call("iwinfo", "txpowerlist", arg)?.results || [], p => p.dbm);
        } catch (e) {
            // 网卡重载或能力查询失败时保留 UCI 配置, 其它网卡继续读取.
        }
    }
    return details;
}
`

// 文件快照只在提交时通过子进程的管道传递. 常规读取返回公开字段.
const wifiRadioCheckCode = wifiCursor + wifiRadioDetailsCode + `
let id = json(fs.stdin.read("all"));
printf("%J", {radios, networks, details:radioDetails(id), before:source ? b64enc(source) : ""});
`

const wifiRadioWriteCode = wifiWritePrelude + `
let v = req.radio, current = "";
if (!devices[v.id] || pending() || !req.expect || b64dec(req.expect) !== source) done("conflict");
// 仅修改选定 wifi-device 中变化的字段, 保留自定义项和所有 wifi-iface.
for (let key in ["channel", "htmode", "txpower"]) {
    let old = cfg.get("wireless", v.id, key) || "";
    if (old === v[key] || (key === "channel" && old === "0" && v.channel === "auto")) continue;
    if (v[key] === "") {
        if (key !== "txpower" || !cfg.delete("wireless", v.id, key)) exit(1);
    } else {
        set(v.id, key, v[key]);
    }
}
` + wifiCommitCode
