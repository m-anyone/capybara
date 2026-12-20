package openwrt

// UCI 和 netifd 的凭据只在本地脚本中比较. 同时检查 hostapd 的实际广播,
// 覆盖同名换密码、停用、删除和缩减频段后旧接口仍在工作的情况.
const wifiReloadStatusCode = wifiCursor + wifiClientsCode + deviceBlockRuntimeCode + `
let target = json(fs.stdin.read("all"));
function radioSettings(id, radio) {
    // 停用的设备等下次启用时直接读取正式配置. 运行值未上报时等待下一次核对.
    if (devices[id].disabled && !radio.up) return "ready";
    if (!radio.up || radio.disabled) {
        for (let s in interfaces)
            if (s.device === id && !inactive(s)) return "stale";
        return "ready";
    }
    if (!radio.config) return "waiting";
    for (let key in ["channel", "htmode", "txpower"]) {
        let configured = cfg.get("wireless", id, key) || "";
        let actual = radio.config[key] == null ? "" : radio.config[key];
        if (key === "channel" && index(["", "0", "auto"], configured) >= 0 &&
            index(["", "0", "auto"], "" + actual) >= 0) continue;
        if (configured && actual === "") return "waiting";
        if (configured !== "" + actual) return "stale";
    }
    return "ready";
}
function reloadState() {
    let bus = require("ubus").connect(null, 1);
    let status = bus && bus.call("network.wireless", "status", {});
    if (type(status) !== "object") return "waiting";
    if (target.blockMAC) return deviceBlockState(bus, status, target.blockMAC);
    let stale = false, selected = groups[target.section];
    for (let id in target.radios) {
        let radio = status[id];
        if (!radio && (!devices[id] || devices[id].disabled)) continue;
        if (!radio || radio.up == null) return "waiting";
        if (radio.pending && !radio.retry_setup_failed) return "waiting";
        if (!devices[id]) { stale = true; continue; }
        if (!target.section) return radioSettings(id, radio);
        if (devices[id].disabled && !radio.up) continue;
        if (type(radio.interfaces) !== "array") return "waiting";
        let active = {};
        for (let s in interfaces) {
            if (s.device !== id || s.mode !== "ap") continue;
            // 同一网卡上的其它热点只用于识别现存接口. 它们的认证状态各自核验.
            if (selected && index(selected, s) < 0) {
                for (let iface in radio.interfaces)
                    if (iface.section === s[".name"] || (s[".anonymous"] && iface.config?.ssid === s.ssid))
                        active[iface.ifname] = true;
                continue;
            }
            for (let iface in radio.interfaces)
                if (iface.section === s[".name"] && (!iface.config?.mode || iface.config.ssid == null))
                    return "waiting";
            if (inactive(s)) continue;
            let iface = apInterface(status, s);
            if (!radio.up || radio.disabled || radio.retry_setup_failed || !iface?.ifname || active[iface.ifname]) {
                stale = true;
                continue;
            }
            let dev = iface.ifname, conf = iface.config;
            active[dev] = true;
            let auth = split(s.encryption || "none", "+")[0];
            if (index(["psk", "psk2", "psk-mixed", "sae", "sae-mixed"], auth) >= 0 && !s.key ||
                s.key && !conf.key && s.encryption === conf.encryption ||
                network(s) && !network(conf) || auth !== "none" && !conf.encryption) return "waiting";
            if ((network(conf) || "") !== (network(s) || "") ||
                (conf.encryption || "none") !== (s.encryption || "none") ||
                conf.key !== s.key) stale = true;
            let ap = bus.call("hostapd." + dev, "get_status", {});
            if (!ap?.status || ap.ssid == null || ap.dfs?.cac_active ||
                index(["UNINITIALIZED", "COUNTRY_UPDATE", "ACS", "HT_SCAN", "DFS"], ap.status) >= 0)
                return "waiting";
            if (ap.status !== "ENABLED" || ap.ssid !== s.ssid) stale = true;
        }
        for (let iface in radio.interfaces) {
            if (!iface.ifname || iface.config?.mode !== "ap") continue;
            if (!active[iface.ifname]) stale = true;
            active[iface.ifname] = false;
        }
    }
    return stale ? "stale" : "ready";
}
let state = "waiting";
try {
    if (source != null && !length(uci.cursor().changes("wireless"))) state = reloadState();
} catch (e) {}
// 检查期间管理员可能提交了新配置, 或刚有尚未应用的变更.
if (fs.readfile(path) !== source || length(uci.cursor().changes("wireless"))) state = "waiting";
printf("%J", state);
`
