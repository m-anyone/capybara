// 独立网桥按热点授权, 原生 LAN 按现有区域策略处理. 整批规则由 nft 原子提交.
function accessRules(lan, ports, wifi, management, bridgeMAC, inheritLAN, limits) {
    function device(name) {
        if (type(name) !== "string" || name === "lo") exit(1);
        let m = match(name, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/);
        if (!m || m[0] !== name) exit(1);
    }
    device(lan);
    if (type(ports) !== "array" || type(wifi) !== "array" ||
        type(management) !== "array" || !length(management)) exit(1);
    let tcp = [], wired = [], allowed = [];
    for (let port in management) {
        if (type(port) !== "int" || port < 1 || port > 65535) exit(1);
        if (index(tcp, port) < 0) push(tcp, port);
    }
    for (let dev in ports) {
        device(dev);
        if (index(wired, dev) < 0) push(wired, dev);
    }
    function checkWiFi(dev) {
        device(dev);
        if (!match(dev, /^br-cbw[0-9a-f]{8}$/) || dev === lan || index(wired, dev) >= 0) exit(1);
    }
    for (let dev in wifi) {
        checkWiFi(dev);
        if (index(allowed, dev) < 0) push(allowed, dev);
    }

    // 不同桥成员的 MAC 可能各异, 在进入网桥前按桥的 MAC 判断是否送往路由器.
    let localFrame = "meta pkttype host";
    if (length(wired) && bridgeMAC != null) {
        if (type(bridgeMAC) !== "string" || length(bridgeMAC) !== 17 ||
            !match(bridgeMAC, /^[0-9a-fA-F][02468aAcCeE](:[0-9a-fA-F]{2}){5}$/) ||
            bridgeMAC === "00:00:00:00:00:00") exit(1);
        localFrame = "ether daddr " + bridgeMAC;
    }

    let result = "destroy table inet capybara_wire\ntable inet capybara_wire {\n chain cb_access_v1 { }\n";
    let chain = "inet fw4 capybara_access";
    let rules = "flush chain " + chain + "\n", add = "add rule " + chain + " iifname ";
    if (index(wired, lan) >= 0) {
        if (length(wired) !== 1) exit(1);
        // 单独的物理 LAN 可在 input 直接识别.
        rules += add + '"' + lan + '" accept comment "cb-wired"\n';
    } else if (length(wired)) {
        // 同桥的有线和无线进入 input 后共用一个接口名. 在有线成员入口保留来源位.
        let marked = "meta mark & 0x40000000 != 0";
        let clear = "meta mark set meta mark & 0xbfffffff";
        let targets = "{ " + join(", ", tcp) + " }", matchTCP = "tcp dport " + targets;
        for (let i = 0; i < length(wired); i++) {
            result += sprintf(" chain ingress_%d {\n  type filter hook ingress device \"%s\" priority -300; policy accept;\n", i, wired[i]);
            result += "  " + localFrame + " " + matchTCP + " meta mark set meta mark | 0x40000000\n }\n";
        }
        // 在策略路由前归还转发包的来源位. 目的地址转换后重新判断本机流量.
        for (let priority in [-450, -90]) {
            result += sprintf(" chain cleanup_%d {\n  type filter hook prerouting priority %d; policy accept;\n", -priority, priority);
            let original = priority == -450 ? matchTCP : "meta l4proto tcp ct original proto-dst " + targets;
            result += '  iifname "' + lan + '" ' + marked + " " + original + " fib daddr type != local " + clear + "\n }\n";
        }
        rules += add + '"' + lan + '" ' + marked + " " + clear + ' accept comment "cb-wired"\n';
        // 同桥 WiFi 与有线共用 iifname. 未命中有线标记的流量交还 fw4,
        // 继续执行原 input 链上的拒绝规则、连接跟踪和 LAN 区域策略.
        if (inheritLAN === true && !match(lan, /^br-cbw[0-9a-f]{8}$/))
            rules += add + '"' + lan + '" return comment "cb-lan-inherit"\n';
    }
    for (let dev in allowed)
        rules += add + '"' + dev + '" meta nfproto ipv4 accept comment "cb-wifi-' + dev + '"\n';

    // 双频共用独立网桥, 每桥每方向一个令牌桶. 通过接口名匹配, 开机时网桥可稍后上线.
    for (let dir in ["upload", "download"]) {
        let up = dir === "upload", body = "";
        for (let name, limit in limits || {}) {
            let dev = "br-" + name, rate = limit[dir];
            checkWiFi(dev);
            if (type(rate) !== "int" || rate < 0 || rate > 10000000) exit(1);
            if (rate === 0) continue;
            // 每 Kbps 为 125 字节每秒, 注释保留原始速率供系统核对.
            body += sprintf('  %s "%s" limit rate over %d bytes/second burst 65536 bytes counter drop comment "cb-limit-%s-%s-%d"\n',
                up ? "iifname" : "oifname", dev, rate * 125, dir, name, rate);
        }
        if (body)
            result += sprintf(" chain wifi_%s {\n  type filter hook %s; policy accept;\n%s }\n",
                dir, up ? "prerouting priority -310" : "postrouting priority 110", body);
    }
    return result + "}\n" + rules + "add rule " + chain + ' drop comment "cb-deny-v4"\n';
}
