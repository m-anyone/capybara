package openwrt

// 使用 netifd 返回的运行时接口名读取关联表. 只向浏览器提供每个网络的去重数量.
const wifiClientsCode = `
function apDevice(status, section) {
    let matches = [];
    for (let iface in status[section.device]?.interfaces || []) {
        if (!iface.ifname || iface.config?.mode !== "ap" || iface.config?.ssid !== section.ssid) continue;
        if (iface.section === section[".name"]) return iface.ifname;
        if (section[".anonymous"] && (!iface.section || match(iface.section, /^@wifi-iface\[[0-9]+\]$/)))
            push(matches, iface.ifname);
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
function updateCounts(bus, networks) {
    let status = bus.call("network.wireless", "status", {}) || {};
    for (let entry in networks) {
        if (entry.disabled) continue;
        let seen = {}, complete = true;
        for (let section in groups[entry.id]) {
            let dev = apDevice(status, section);
            if (!dev || !collectClients(bus, dev, seen)) {
                complete = false;
                break;
            }
        }
        // 任一频段在重载或无法查询时返回空值, 下次刷新重新采样.
        if (complete) entry.connected = length(seen);
    }
}
function addConnected(config) {
    if (!length(config.networks)) return;
    for (let entry in config.networks) entry.connected = entry.disabled ? 0 : null;
    try {
        let bus = require("ubus").connect(null, 1);
        if (bus) updateCounts(bus, config.networks);
    } catch (e) {
        // 保留无线配置和已知的设备数.
    }
}
`
