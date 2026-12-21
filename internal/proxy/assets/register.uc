// 只维护专用 include. 读写正式防火墙配置, 遇到 LuCI 待提交改动或管理员自定义段时保留现场.
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let path = "/etc/config/firewall", original = fs.readfile(path);
if (!original || !cfg.load(path)) exit(1);
let name = "capybara_proxy", old = cfg.get_all("firewall",name);
let spec = {type:"script", fw4_compatible:"1", path:"/etc/hotplug.d/iface/96-capybara-proxy"};
cfg.foreach("firewall","include",function(s) {
    if (s.path === spec.path && s[".name"] !== name) exit(3);
});
if (old) {
    if (old[".type"] !== "include") exit(3);
    for (let k,v in spec) if (old[k] !== v) exit(3);
    for (let k,v in old) if (substr(k,0,1) !== "." && !(k in spec)) exit(3);
}
let want = ARGV[0] === "on";
if (ARGV[0] === "check") exit(old ? 0 : 1);
if (ARGV[0] === "probe") exit(length(uci.cursor().changes("firewall")) ? 3 : 0);
if (!want && ARGV[0] !== "off") exit(1);
if (!!old === want) exit(0);
if (want) {
    if (!cfg.set("firewall",name,"include")) exit(1);
    for (let k,v in spec) if (!cfg.set("firewall",name,k,v)) exit(1);
} else if (!cfg.delete("firewall",name)) exit(1);
if (length(uci.cursor().changes("firewall")) || fs.readfile(path) !== original) exit(3);
if (!cfg.commit("firewall")) exit(1);
