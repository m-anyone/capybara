// 本功能只在路由优先级和表号均空闲时取得所有权. 每步重读并核对实际路由,
// 处理系统网络重新加载或上次只完成一个地址族的情况.
function routeState(ip) {
    let rules = query(ip + " rule show"), routes = query(ip + " route show table all");
    if (rules == null || routes == null) exit(1);
    let rule = false, route = false;
    for (let line in split(rules,"\n")) {
        if (!match(line, /^12092:| (lookup|table) 209([ \t]|$)/)) continue;
        if (rule || !match(trim(line), /^12092:[ \t]+from all fwmark 0x20000000\/0x20000000 (lookup|table) 209$/)) exit(3);
        rule = true;
    }
    for (let line in split(routes,"\n")) {
        if (!match(line, / table 209([ \t]|$)/)) continue;
        if (route || !match(line, /^local (default|::\/0|0\.0\.0\.0\/0) dev lo table 209( |$)/)) exit(3);
        route = true;
    }
    return {rule,route};
}
function proxyRoutes(up) {
    let owner = runDir + "/routes";
    if (!fs.lstat(owner)) {
        if (!up) return;
        for (let ip in ["/sbin/ip -4","/sbin/ip -6"]) {
            let state = routeState(ip);
            if (state.rule || state.route) exit(3);
        }
        save(owner, "v1");
    }
    if (fs.readfile(owner) !== "v1") exit(3);
    for (let ip in ["/sbin/ip -4","/sbin/ip -6"]) {
        let state = routeState(ip);
        let action = up ? " add " : " del ";
        let rule = ip + " rule" + action + "pref 12092 fwmark 0x20000000/0x20000000 lookup 209";
        let route = ip + " route" + action + "local default dev lo table 209";
        if (!up && state.rule && system(rule)) exit(1);
        if (state.route != up && system(route)) exit(1);
        if (up && !state.rule && system(rule)) exit(1);
        if (state.rule != up || state.route != up) {
            state = routeState(ip);
            if (state.rule != up || state.route != up) exit(1);
        }
    }
    if (!up) fs.unlink(owner);
}
