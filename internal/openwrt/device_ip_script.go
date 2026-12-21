package openwrt

// 同一 host 可同时有固定地址和主机名. 每次按 MAC 重新定位段, 只比较和修改 IPv4.
// 既有的多设备, 通配和带条件的记录交回 LuCI, 避免影响同一规则下的其它设备.
const deviceIPCode = deviceHostStart + `
function reply(state, row) {
    printf("%J", {state, record:row ? {ip:row.ip} : null});
    exit(0);
}
function read(config) {
    if (!config.load(path)) exit(1);
    let row = deviceHostRecords(config, mac)[mac];
    if (!row) return {ip:""};
    if (row.kind === "unsupported" || (row.ip != null &&
        (type(row.ip) !== "string" || !match(row.ip, /^[0-9]{1,3}(\.[0-9]{1,3}){3}$/))))
        reply("unsupported");
    return {ip:row.ip || "", id:row.id};
}
function same(a, b) { return a.ip === b.ip; }
` + deviceHostCheck + `
let id = current.id;
if (next.ip) {
    // 在同一次 UCI 读取中核对全部静态租约, 包括已经离线的设备.
    config.foreach("dhcp", "host", function(s) {
        if (s[".name"] === id || !s.ip) return;
        let ips = type(s.ip) === "array" ? s.ip : split(s.ip, /[ ,\t]+/);
        if (index(ips, next.ip) >= 0) reply("conflict");
    });
    if (!id) {
        id = config.add("dhcp", "host");
        if (!id || !config.set("dhcp", id, "capybara", deviceIPMarker) ||
            !config.set("dhcp", id, "mac", mac)) exit(1);
    }
    if (!config.set("dhcp", id, "ip", next.ip)) exit(1);
} else {
    if (!id) exit(1);
    let s = config.get_all("dhcp", id);
    if (ownsHostField(s, mac, "ip")) {
        if (!config.delete("dhcp", id)) exit(1);
    } else if (!config.delete("dhcp", id, "ip")) exit(1);
}
` + deviceHostCommit
