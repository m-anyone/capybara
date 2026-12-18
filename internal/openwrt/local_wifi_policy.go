package openwrt

// 从正式的网桥和防火墙配置读取开关状态. 只有卡皮巴拉管理的独立网段才有网关字段.
const wifiPolicyCode = `
function wifiPolicy(name) {
    if (!name || !match(name, /^cbw[0-9a-f]{8}$/)) return null;
    let net = cfg.get_all("network", name);
    let zone = cfg.get_all("firewall", name);
    if (net?.device !== "br-" + name || zone?.name !== name || !net.ipaddr) return null;
    function enabled(id, src, dest) {
        let r = cfg.get_all("firewall", name + "_" + id);
        return r?.src === src && r.dest === dest && r.target === "ACCEPT";
    }
    return {
        gateway: net.ipaddr,
        ports: cfg.get("firewall", name + "_admin", "dest_port"),
        internet: enabled("wan", name, "wan"),
        admin: enabled("admin", name, null),
        lan: enabled("lan", name, "lan") && enabled("wired", "lan", name)
    };
}
`
