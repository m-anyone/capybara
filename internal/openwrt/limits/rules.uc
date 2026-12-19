// UCI 和网卡名称均按固定格式校验后才写入 nft 规则. 所有内网口共用同一对限速链.
function limitRules(rows, names) {
    let result = {script: "destroy table netdev capybara_limits\n", marker:"", hooks:[], count:0};
    if (!length(rows)) return result;
    if (length(rows) > 256) exit(1);
    let previous = "";
    for (let row in rows) {
        if (type(row.mac) != "string" || length(row.mac) != 17 ||
            !match(row.mac, /^[0-9a-f][02468ace](:[0-9a-f]{2}){5}$/) ||
            row.mac === "00:00:00:00:00:00" || row.mac <= previous ||
            (!row.upload && !row.download)) exit(1);
        previous = row.mac;
    }
    let ports = [];
    for (let dev in sort(names)) {
        if (type(dev) != "string" || !match(dev, /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$/)) exit(1);
        if (index(ports, dev) < 0) push(ports,dev);
    }

    let body = "";
    for (let dir in ["up","down"]) {
        let up = dir === "up";
        body += " chain " + dir + " {\n";
        for (let row in rows) {
            let rate = up ? row.upload : row.download;
            if (type(rate) != "int" || rate < 0 || rate > 10000000) exit(1);
            if (rate == 0) continue;
            // 每 Kbps 为 125 字节每秒. 允许聚合数据包的短时突发.
            body += sprintf("  ether %s %s limit rate over %d bytes/second burst 65536 bytes counter drop\n",
                up ? "saddr" : "daddr", row.mac, rate * 125);
            result.count++;
        }
        body += " }\n";
        for (let i = 0; i < length(ports); i++) {
            let hook = sprintf("hook %s device \"%s\"", up ? "ingress" : "egress", ports[i]);
            push(result.hooks, hook);
            body += sprintf(" chain %s_%d {\n  type filter %s priority -300; policy accept;\n  ether type { ip, ip6 } jump %s\n }\n", dir, i, hook, dir);
        }
    }
    // 对规范化的输入计算版本标记, 重复网络事件保留当前计数器和限速桶.
    let key = join(",", ports);
    for (let row in rows) key += sprintf("/%s:%d:%d", row.mac, row.upload, row.download);
    let a = 5381, b = 0;
    for (let i = 0; i < length(key); i++) {
        let ch = ord(key, i);
        a = (a * 33 + ch) & 0xffffffff;
        b = (b * 65599 + ch) & 0xffffffff;
    }
    result.marker = sprintf("chain cb_limits_v1_sys_%08x%08x", a, b);
    result.script += "table netdev capybara_limits {\n " + result.marker + " { }\n" + body + "}\n";
    return result;
}
