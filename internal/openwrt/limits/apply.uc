// 只在确认规则表属于本功能时替换它. 所有 nft 命令固定, 配置数据只通过标准输入传递.
let rules = limitRules(rows, localPorts);
let query = fs.popen("/usr/sbin/nft -n list table netdev capybara_limits 2>/dev/null", "r");
if (!query) exit(1);
let table = query.read("all") || "";
if (query.close() !== 0) {
    query = fs.popen("/usr/sbin/nft list tables netdev", "r");
    if (!query) exit(1);
    let tables = query.read("all") || "";
    if (query.close() !== 0 || index(tables, "table netdev capybara_limits\n") >= 0) exit(1);
    table = "";
}
if (table && index(table, "chain cb_limits_v1_") < 0) exit(1);
if (!table && !length(rows)) exit(0);
if (rules.marker && index(table, rules.marker) >= 0 &&
    length(split(table, "limit rate over ")) === rules.count + 1 &&
    length(split(table, " jump ")) === length(rules.hooks) + 1) {
    let plain = replace(replace(table, /"/g, ""), /\s+/g, " ");
    if (!length(filter(rules.hooks, h => index(plain, replace(h, /"/g, "") + " ") < 0))) exit(0);
}
// 单批提交. 接口变化或内核拒绝时原表仍生效.
let apply = fs.popen("/usr/sbin/nft -f -", "w");
if (!apply || apply.write(rules.script) !== length(rules.script) || apply.close() !== 0) exit(1);
