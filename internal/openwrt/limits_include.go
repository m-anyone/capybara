package openwrt

// 只认完整匹配的固定脚本段. 存在同名配置或并发编辑时保留用户设置.
const limitIncludeRead = `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let path = "/etc/config/firewall", original = fs.readfile(path);
let id = "capybara_limits";
if (original == null || !cfg.load(path)) exit(1);
let spec = {type:"script", path:"` + LimitHookPath + `", fw4_compatible:"1"};
let existing = cfg.get_all("firewall", id);
if (existing) {
    if (existing[".type"] !== "include") exit(1);
    for (let k,v in spec) if (existing[k] !== v) exit(1);
    for (let k,v in existing) if (substr(k,0,1) !== "." && !(k in spec)) exit(1);
}
`

// 开机时网桥可能尚未上线. 独立检查正式配置中的系统入口, 也能识别仅删除了部分文件的情况.
const limitRegisteredCode = limitIncludeRead + `
printf("%J", !!existing);
`

const limitIncludeCode = limitIncludeRead + `
let undo = json(fs.stdin.read("all"));
if (!!existing === !undo) { print('{"added":false}'); exit(0); }
if (undo) {
    if (!cfg.delete("firewall", id)) exit(1);
} else {
    if (!cfg.set("firewall", id, "include")) exit(1);
    for (let k,v in spec) if (!cfg.set("firewall", id, k, v)) exit(1);
}
if (length(uci.cursor().changes("firewall")) || fs.readfile(path) !== original ||
    !cfg.commit("firewall")) exit(1);
printf("%J", {added:!undo});
`
