// 只登记固定的三个 include. 识别完整的受管段, 让其他编辑和未提交配置保持原状.
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let path = "/etc/config/firewall", original = fs.readfile(path);
let remove = json(fs.stdin.read("all")), added = [], changed = false;
if (!original || !cfg.load(path)) exit(1);
let specs = {
    capybara_access_table: {type:"nftables", position:"table-prepend", path:"/etc/capybara-access-table.nft"},
    capybara_access_input: {type:"nftables", position:"chain-prepend", chain:"input", path:"/etc/capybara-access-input.nft"},
    capybara_access_hook: {type:"script", fw4_compatible:"1", path:"/etc/hotplug.d/iface/94-capybara-access"}
};
cfg.foreach("firewall", "include", function(s) {
    for (let id, spec in specs) if (s.path === spec.path && id !== s[".name"]) exit(1);
});
for (let id, spec in specs) {
    let old = cfg.get_all("firewall", id);
    if (old) {
        if (old[".type"] !== "include") exit(1);
        for (let key,value in spec) if (old[key] !== value) exit(1);
        for (let key,value in old) if (substr(key,0,1) !== "." && !(key in spec)) exit(1);
        if (remove && index(remove,id) >= 0) {
            if (!cfg.delete("firewall",id)) exit(1);
            changed = true;
        }
    } else if (!remove) {
        if (!cfg.set("firewall",id,"include")) exit(1);
        for (let key,value in spec) if (!cfg.set("firewall",id,key,value)) exit(1);
        push(added,id);
        changed = true;
    }
}
if (changed && (length(uci.cursor().changes("firewall")) || fs.readfile(path) !== original ||
    !cfg.commit("firewall"))) exit(1);
printf("%J", {added});
