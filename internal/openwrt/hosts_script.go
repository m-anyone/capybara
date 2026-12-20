package openwrt

// 只管理本服务标记的 domain 段, 名称和地址都作为数据经标准输入传递.
// 从绝对路径读取正式配置, 避免连带提交其它会话暂存的修改.
const hostsCursor = `
let uci = require("uci");
let config = uci.cursor();
if (!config.load("/etc/config/dhcp")) exit(1);
let ids = [], hosts = [];
config.foreach("dhcp", "domain", function(s) {
    if (s.capybara !== "host-v1" || s.instance) return;
    push(ids, s[".name"]);
    push(hosts, {name:s.name, ip:s.ip});
});
`

const hostsReadCode = hostsCursor + `
printf("%J", hosts);
`

const hostsCheckedReadCode = hostsCursor + `
if (length(uci.cursor().changes("dhcp"))) { print("pending"); exit(0); }
printf("%J", hosts);
`

// DNS 映射和设备主机名共用名称检查. 排除本次改写的记录, 同时检查短名称和本地域名.
const reservedHostNames = `
function reservedHostNames(config, excluded) {
    let reserved = {}, domains = [], leases = [];
    function reserve(names) {
        if (type(names) == "array") names = join(" ", names);
        if (type(names) != "string") return;
        for (let key in split(names, /[ ,\t]+/))
            if (length(key)) reserved[lc(replace(key, /\.$/, ""))] = true;
    }
    config.foreach("dhcp", null, function(s) {
        if (index(excluded, s[".name"]) >= 0) return;
        let kind = s[".type"];
        if (kind == "domain" || kind == "hostrecord") reserve(s.name);
        if (kind == "cname") reserve(s.cname);
        if (kind == "dnsmasq" && s.domain) push(domains, lc(replace(s.domain, /\.$/, "")));
        if (kind == "host" && s.name && s.enable !== "0") push(leases, s.name);
    });
    for (let name in leases) {
        reserve(name);
        for (let suffix in domains) reserve(name + "." + suffix);
    }
    for (let row in split(require("fs").readfile("/etc/hosts") || "", "\n")) {
        let names = split(trim(split(row, "#")[0]), /[ \t]+/);
        shift(names);
        reserve(names);
    }
    return {reserved, domains};
}
`

const hostsWriteCode = hostsCursor + reservedHostNames + `
let update = json(require("fs").stdin.read("all"));
if (length(uci.cursor().changes("dhcp"))) { print("pending"); exit(0); }
// 写锁外的 UCI 修改也需要向页面报告版本变化.
if (length(update.previous) !== length(hosts)) { print("stale"); exit(0); }
for (let i = 0; i < length(hosts); i++) {
    let h = hosts[i], old = update.previous[i];
    if (h.name !== old.name || h.ip !== old.ip) { print("stale"); exit(0); }
}
let reserved = reservedHostNames(config, ids).reserved;
for (let h in update.next) {
    if (reserved[h.name]) { print("conflict"); exit(0); }
}
for (let id in ids)
    if (!config.delete("dhcp", id)) exit(1);
for (let h in update.next) {
    let id = config.add("dhcp", "domain");
    if (!id || !config.set("dhcp", id, "capybara", "host-v1") ||
        !config.set("dhcp", id, "name", h.name) ||
        !config.set("dhcp", id, "ip", h.ip)) exit(1);
}
if (!config.commit("dhcp")) exit(1);
print("ok");
`
