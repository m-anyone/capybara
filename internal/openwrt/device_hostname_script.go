package openwrt

// 版本只覆盖当前 MAC 的名称和托管方式. 提交前另行检查读入的文件, 保护脚本执行期间的外部编辑.
const deviceHostnameCode = deviceHostStart + reservedHostNames + `
function reply(state, row) {
    let record = row ? {kind:row.kind, hostname:row.hostname} : null;
    printf("%J", {state, record});
    exit(0);
}
function read(config) {
    if (!config.load(path)) exit(1);
    let row = deviceHostRecords(config, mac)[mac] || {kind:"absent", hostname:""};
    if (row.kind === "unsupported") reply("unsupported");
    return row;
}
function same(a, b) {
    return a.kind === b.kind && a.hostname === b.hostname;
}
` + deviceHostCheck + `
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
` + deviceHostCommit
