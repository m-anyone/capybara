package openwrt

// 按这一台设备核对 netifd 已加载的 MAC 过滤配置, 同时确认 hostapd 已解除关联.
// 停用的 AP 在下次启用时直接加载正式名单, 仍须检查磁盘上的规则.
const deviceBlockRuntimeCode = `
function denies(s, mac) {
    if (s.macfilter !== "deny") return false;
    for (let value in s.maclist)
        if (lc(value) === mac) return true;
    return false;
}
function deviceBlockState(bus, status, mac) {
    if (blockedMACs == null) return "conflict";
    let blocked = index(blockedMACs, mac) >= 0, active = {}, stale = false;
    for (let s in interfaces) {
        if (s.mode !== "ap") continue;
        let denied = denies(s, mac);
        if (blocked && !denied) return "conflict";
        let radio = status[s.device];
        if (radio?.pending) return "waiting";
        if (inactive(s)) continue;
        if (!radio || type(radio.interfaces) !== "array") return "waiting";
        let iface = apInterface(status, s), dev = iface?.ifname;
        if (!radio.up || radio.disabled || radio.retry_setup_failed || !dev || active[dev]) {
            stale = true;
            continue;
        }
        active[dev] = true;
        if (denies(iface.config, mac) !== denied) {
            stale = true;
            continue;
        }
        let ap = bus.call("hostapd." + dev, "get_status", {});
        if (!ap?.status || ap.ssid == null || ap.dfs?.cac_active ||
            index(["UNINITIALIZED","COUNTRY_UPDATE","ACS","HT_SCAN","DFS"], ap.status) >= 0)
            return "waiting";
        if (ap.status !== "ENABLED" || ap.ssid !== s.ssid) {
            stale = true;
            continue;
        }
        if (blocked) {
            let seen = {};
            if (!collectClients(bus, dev, seen)) return "waiting";
            // 仅在正式名单与运行配置都拒绝目标 MAC 时断开仍保留的旧连接.
            if (seen[mac]) {
                if (fs.readfile(path) !== source || length(uci.cursor().changes("wireless"))) return "waiting";
                bus.call("hostapd." + dev, "del_client", {addr:mac,reason:1,deauth:true});
                seen = {};
                if (!collectClients(bus, dev, seen) || seen[mac]) return "waiting";
            }
        }
    }
    // 同时识别重载后仍在运行的旧接口, 避免仅检查新接口就清理恢复记录.
    for (let id, radio in status)
        for (let iface in radio.interfaces)
            if (iface.ifname && iface.config?.mode === "ap" && !active[iface.ifname]) stale = true;
    return stale ? "stale" : "ready";
}
`
