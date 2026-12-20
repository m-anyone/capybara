package openwrt

// 网卡信息、热点运行状态和设备计数共用同一份 netifd 快照.
const wifiBusCode = `
function wirelessData() {
    let bus = null, status = {};
    try {
        bus = require("ubus").connect(null, 1);
        if (bus) status = bus.call("network.wireless", "status", {}) || {};
    } catch (e) {}
    return { bus, status };
}
`

const wifiClientsCode = wifiBusCode + `
function apInterface(status, section) {
    let matches = [];
    for (let iface in status[section.device]?.interfaces || []) {
        if (iface.config?.mode !== "ap" || iface.config?.ssid !== section.ssid) continue;
        if (iface.section === section[".name"]) return iface;
        if (section[".anonymous"] && (!iface.section || match(iface.section, /^@wifi-iface\[[0-9]+\]$/)))
            push(matches, iface);
    }
    // 匿名段在 netifd 中可能使用 @wifi-iface[N]. 配置和运行时均唯一时才按 SSID 回退,
    // 避免同名 AP 只有一个在线时把它的设备数同时记到另一条记录.
    if (length(matches) !== 1) return null;
    for (let id, group in groups)
        for (let other in group)
            if (other[".name"] !== section[".name"] && other[".anonymous"] &&
                other.device === section.device && other.ssid === section.ssid) return null;
    return matches[0];
}
function collectClients(bus, dev, seen) {
    let clients = bus.call("hostapd." + dev, "get_clients", {})?.clients;
    if (type(clients) === "object") {
        for (let mac, info in clients)
            if (info.assoc !== false && info.assoc !== 0) seen[lc(mac)] = true;
        return true;
    }
    let stations = bus.call("iwinfo", "assoclist", { device: dev })?.results;
    if (type(stations) !== "array") return false;
    for (let station in stations)
        if (station.mac) seen[lc(station.mac)] = true;
    return true;
}
// 仅采集本频段的固定字段. 同一网卡上的其他热点即使正常运行也不能代替当前热点.
function sampleBand(bus, status, section, report, seen) {
    let radio = status[section.device];
    if (!radio) return false;
    report.pending = !!radio.pending;
    report.setupFailed = !!radio.retry_setup_failed;
    if (radio.up != null) report.up = !!radio.up;
    if (radio.disabled) { report.mismatch = true; return false; }
    if (type(radio.interfaces) !== "array") return false;
    let iface = apInterface(status, section);
    if (!iface) { report.mismatch = true; return false; }
    let dev = iface.ifname;
    if (!dev) { report.missing = true; return false; }
    let ap = null;
    try { ap = bus.call("hostapd." + dev, "get_status", {}); } catch (e) {}
    // 重载期间接口名可能被重新分配. 校验实际 SSID 后再读取状态和关联表.
    if (ap?.ssid != null && ap.ssid !== section.ssid) { report.mismatch = true; return false; }
    if (type(ap?.status) === "string") report.status = ap.status;
    report.cac = !!ap?.dfs?.cac_active;
    if (!report.status && !report.cac && !report.setupFailed) report.ifname = dev;
    return collectClients(bus, dev, seen);
}
function sampleNetwork(entry, wireless) {
    let seen = {}, complete = true, reports = {};
    for (let section in groups[entry.id]) {
        // 单个接口重载或 ubus 查询出错时继续采集其他频段.
        let report = {};
        reports[section.device] = report;
        try {
            if (!sampleBand(wireless.bus, wireless.status, section, report, seen)) complete = false;
        } catch (e) {
            complete = false;
        }
    }
    // 任一频段在重载或无法查询时返回空值, 下次刷新重新采样.
    entry.connected = complete ? length(seen) : null;
    return {reports, seen};
}
function addRuntime(config, wireless) {
    config.runtime = {};
    for (let entry in config.networks) {
        entry.connected = entry.disabled ? 0 : null;
        if (entry.disabled) continue;
        config.runtime[entry.id] = sampleNetwork(entry, wireless).reports;
    }
}
`
