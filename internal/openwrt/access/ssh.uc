// 按地址监听的实例只允许访问相应的 IPv4 地址, 保护其它地址上的同端口服务.
function sshAddresses(name) {
    let result = [];
    try {
        let bus = require("ubus").connect(null, 1);
        let status = bus.call("network.interface." + name, "status", {});
        for (let item in status?.["ipv4-address"] || []) {
            let addr = item.address;
            if (type(addr) !== "string" || !match(addr, /^[0-9]{1,3}(\.[0-9]{1,3}){3}$/)) continue;
            if (length(filter(split(addr, "."), part => int(part) > 255 || "" + int(part) !== part))) continue;
            push(result, addr);
        }
    } catch (e) {}
    return result;
}

// DirectInterface 绑定网卡并优先于 Interface. 接口上线后由 hotplug 重新读取地址.
function sshInstances(cfg) {
    let instances = [], addresses = {};
    if (!cfg.load("/etc/config/dropbear")) return instances;
    cfg.foreach("dropbear", "dropbear", function(s) {
        let port = s.Port == null ? "22" : s.Port;
        if (s.enable != null && (type(s.enable) !== "string" ||
            index(["1","on","true","yes"], lc(s.enable)) < 0)) return;
        if (type(port) !== "string" || !match(port, /^[1-9][0-9]{0,4}$/) || int(port) > 65535) return;
        if (s.DirectInterface != null && type(s.DirectInterface) !== "string" ||
            s.Interface != null && type(s.Interface) !== "string") return;
        if (s.DirectInterface || !s.Interface) {
            push(instances, {port:int(port), network:s.DirectInterface});
            return;
        }
        for (let net in split(s.Interface, /[ \t]+/)) {
            if (net !== "lan" && !match(net, /^cbw[0-9a-f]{8}$/)) continue;
            if (!(net in addresses)) addresses[net] = sshAddresses(net);
            for (let ip in addresses[net])
                push(instances, {port:int(port), network:net === "lan" ? null : net, ip});
        }
    });
    return instances;
}

// 只接管结构与当前模板一致的独立热点. 额外的来源限制和自定义区域由原防火墙处理.
function managedSSH(cfg, name, policy, management) {
    if (!policy || policy.ports !== join(" ", management)) return false;
    let spec = sections(name, policy);
    for (let id in [name, name + "_bridge"])
        if (!sameSection(cfg.get_all("network", id), spec.network[id])) return false;
    for (let id in [name, name + "_admin"])
        if (!sameSection(cfg.get_all("firewall", id), spec.firewall[id])) return false;
    return true;
}

function sshTargets(instances, name) {
    let targets = {}, result = [];
    for (let s in instances) {
        if (s.network && s.network !== name) continue;
        let key = (s.ip || "*") + ":" + s.port;
        if (targets[key]) continue;
        targets[key] = true;
        push(result, s);
    }
    return result;
}

// fw4 重载时在连接跟踪放行前安装入口. 接口事件只刷新受管链.
// 已授权和已关闭的热点都跳转到同一个管理链, 其它流量返回系统原有规则.
const sshEntry = 'iifname "br-cbw*" jump capybara_ssh comment "capybara-ssh-v1"';
function sshRules(bridges, installed) {
    let chain = "inet fw4 capybara_ssh";
    let rules = installed ? "flush chain " + chain + "\n" :
        "add chain " + chain + "\ninsert rule inet fw4 input " + sshEntry + "\n";
    for (let dev, targets in bridges) {
        if (length(dev) !== 14 || !match(dev, /^br-cbw[0-9a-f]{8}$/) || type(targets) !== "array") exit(1);
        for (let s in targets) {
            if (type(s.port) !== "int" || s.port < 1 || s.port > 65535) exit(1);
            let family = s.ip ? "ip daddr " + s.ip : "meta nfproto ipv4";
            rules += sprintf('add rule %s iifname "%s" %s tcp dport %d jump capybara_access\n',
                chain, dev, family, s.port);
        }
    }
    return rules;
}
