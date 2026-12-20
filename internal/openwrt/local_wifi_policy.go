package openwrt

// 从正式的网桥和防火墙配置读取开关状态. 只有卡皮巴拉管理的独立网段才有网关字段.
const wifiPolicyCode = `
// 热插拔脚本与管理页共用同一份解析. 只有完整的受管限速段才参与生成规则.
function wifiLimit(name) {
    let s = cfg.get_all("firewall", name + "_limit");
    if (!s || s[".type"] !== "capybara_wifi_limit") return null;
    for (let key in keys(s))
        if (substr(key, 0, 1) !== "." && key !== "upload" && key !== "download") return null;
    for (let value in [s.upload, s.download])
        if (type(value) !== "string" || !match(value, /^(0|[1-9][0-9]{0,7})$/) || int(value) > 10000000)
            return null;
    if (s.upload === "0" && s.download === "0") return null;
    return {upload:int(s.upload), download:int(s.download)};
}
function wifiPolicy(name) {
    if (!name || !match(name, /^cbw[0-9a-f]{8}$/)) return null;
    let net = cfg.get_all("network", name);
    let zone = cfg.get_all("firewall", name);
    if (net?.device !== "br-" + name || zone?.name !== name || !net.ipaddr) return null;
    function enabled(id, src, dest) {
        let r = cfg.get_all("firewall", name + "_" + id);
        return r?.src === src && r.dest === dest && r.target === "ACCEPT";
    }
    let policy = {
        gateway: net.ipaddr,
        ports: cfg.get("firewall", name + "_admin", "dest_port"),
        internet: enabled("wan", name, "wan"),
        admin: enabled("admin", name, null),
        lan: enabled("lan", name, "lan") && enabled("wired", "lan", name)
    };
    let limit = wifiLimit(name);
    if (limit) policy.limit = limit;
    return policy;
}
`
