function syncNetwork(action) {
    let lock = fs.open(runDir + "/lock", "a");
    if (!lock || !lock.lock("x")) exit(1);
    let current = runDir + "/config.json", stamp = runDir + "/applied";
    if (action === "stop") {
        fs.unlink(runDir + "/active");
        applyBatch([], {macs:[]}, false, false, []);
        proxyRoutes(false);
        fs.unlink(stamp);
        fs.unlink(current);
        return;
    }
    if (action !== "start" && !fs.lstat(runDir + "/active")) exit(action == "reload" ? 1 : 0);
    let conf = json(fs.readfile(root + "/config.json"));
    if (!conf.enabled) exit(action == "reload" || action == "start" ? 1 : 0);
    let cfg = require("uci").cursor();
    if (!cfg.load("/etc/config/firewall")) exit(1);
    let bus = require("ubus").connect(null, 2);
    let nets = bus?.call("network.interface","dump",{})?.interface;
    if (type(nets) !== "array") exit(1);
    let env = proxyDevices(cfg, nets);
    let neighbors = length(conf.devices) ? query("/sbin/ip neigh show") : "";
    if (neighbors == null) exit(1);
    let sources = proxySources(conf.devices, env.devices, neighbors, fs.readfile("/tmp/dhcp.leases") || "", time());
    let ports = sort(keys(env.devices)), wan = sort(env.wan);
    let snapshot = sprintf("%J",[ports,wan,sources]);
    let force = action !== "watch" || fs.readfile(stamp) !== snapshot;
    if (!force) return;

    let main = json(fs.readfile(root + "/template.json"));
    // 断电后可能留下不同版本的模板和设备设置, 只允许存在于该模板的完整目标.
    for (let row in conf.devices || [])
        if (row.mode !== "direct" && !main["sub-rules"][row.mode + "-" + row.target]) exit(1);
    main.rules = [...sources.rules, ...main.rules];
    let content = sprintf("%J", main), changed = fs.readfile(current) !== content;
    let starting = action === "start";
    proxyRoutes(true);
    if (starting || changed || action === "reload" || !fs.lstat(stamp)) {
        fs.unlink(stamp);
        // 切换地址映射时先保护受影响设备, 内核接受新配置后再放行对应的 MAC 和地址.
        applyBatch(ports,sources,true,true,wan);
        if (changed) save(current, content);
        if (!starting && !reloadCore(conf.secret)) exit(2);
    }
    applyBatch(ports,sources,false,true,wan);
    save(stamp, snapshot);
    if (starting) save(runDir + "/active","v1");
}
