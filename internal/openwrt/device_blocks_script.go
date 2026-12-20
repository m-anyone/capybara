package openwrt

// 全局名单与各 AP 的原生过滤规则共用一次 wireless 提交. 删除最后一个热点后,
// 名单仍可单独读取, 新热点和扩展的频段也从这里继承.
const deviceBlockHelpers = `
let blockID = "capybara_device_blocks";
// 备注只存放在名单段, 键由规范化的 MAC 生成. 原生过滤列表仅包含地址.
function blockNoteKey(mac) {
    return "note_" + replace(mac, /:/g, "");
}
function deviceBlocks(cursor) {
    let row = cursor.get_all("wireless", blockID);
    if (!row) return [];
    if (row[".type"] !== "capybara_blocks" || type(row.mac) !== "array") return null;
    let seen = {}, blocks = [];
    for (let mac in row.mac) {
        let key = blockNoteKey(mac), note = row[key] ?? "";
        if (!match(mac, /^[a-f0-9][02468ace](:[a-f0-9]{2}){5}$/) ||
            mac === "00:00:00:00:00:00" || seen[key] || type(note) !== "string") return null;
        seen[key] = true;
        push(blocks, {mac, note});
    }
    for (let key in keys(row))
        if (substr(key, 0, 1) !== "." && key !== "mac" && !seen[key]) return null;
    return blocks;
}
function newBlockOptions(macs) {
    return {macfilter:"deny", maclist:macs, capybara_block:macs, capybara_macfilter:"1"};
}
// 仅把完全由名单生成的选项视为普通热点的一部分. 其它过滤规则仍由管理员独立维护.
function simpleBlockOptions(s, macs) {
    if (!length(macs)) return false;
    for (let key, value in newBlockOptions(macs))
        if (sprintf("%J", s[key]) !== sprintf("%J", value)) return false;
    return true;
}
`

const deviceBlockReadCode = deviceBlockHelpers + `
let fs = require("fs"), uci = require("uci"), cfg = uci.cursor();
let path = "/etc/config/wireless";
if (!fs.lstat(path)) print("[]");
else {
    if (!cfg.load(path)) exit(1);
    printf("%J", deviceBlocks(cfg));
}
`

const deviceBlockWriteCode = wifiWritePrelude + wifiWriteGuardCode + `
let current = "", change = req.block, mac = change.mac;
if (source == null || pending()) done("conflict");
guardWiFi(req.guarded, null, keys(devices));
if (blockedMACs == null) done("unsupported");
let pos = index(blockedMACs, mac);
// 另一端可能已取消后又以新备注重新拉黑. 取消时核对用户看到的那条记录.
if ((pos >= 0) !== change.expected || (pos >= 0 && blocks[pos].note !== change.note)) {
    printf("%J", {state:"changed", blocks});
    exit(0);
}

function drop(id, key) {
    if (!cfg.delete("wireless", id, key)) exit(1);
}
function rewrite(id, key, list) {
    if (length(list)) set(id, key, list);
    else drop(id, key);
}
function updateFilter(s) {
    let id = s[".name"], owned = s.capybara_block ?? [], list = s.maclist ?? [];
    if (type(owned) !== "array" || (s.capybara_macfilter != null &&
        (index(["1","disable"], s.capybara_macfilter) < 0 || !length(owned))))
        done("unsupported");
    let own = index(owned, mac) >= 0;
    // 管理员原先已有的拒绝项属于该热点, 取消全局拉黑时继续保留.
    if (!change.blocked && !own) return;
    // 仅在原名单为空时启用已关闭的过滤, 记录原始写法用于清理.
    let off = s.macfilter == null || s.macfilter === "disable";
    if (type(list) !== "array" || s.macfile != null ||
        (s.macfilter !== "deny" && (!off || length(list) || length(owned))))
        done("unsupported");
    let options = s.hostapd_bss_options;
    for (let option in type(options) === "string" ? [options] : options)
        if (match(option, /^[ \t]*(macaddr_acl|accept_mac_file|deny_mac_file)[ \t]*=/)) done("unsupported");
    let matches = filter(list, value => lc(value) === mac);
    if (change.blocked) {
        if (own) done("unsupported");
        if (length(matches)) return;
        if (off) {
            set(id, "macfilter", "deny");
            set(id, "capybara_macfilter", s.macfilter || "1");
        }
        push(owned, mac);
        push(list, mac);
    } else {
        if (length(matches) !== 1) done("unsupported");
        owned = filter(owned, value => value !== mac);
        list = filter(list, value => lc(value) !== mac);
        if (!length(owned) && s.capybara_macfilter) {
            if (!length(list)) {
                if (s.capybara_macfilter === "disable") set(id, "macfilter", "disable");
                else drop(id, "macfilter");
            }
            drop(id, "capybara_macfilter");
        }
    }
    rewrite(id, "maclist", list);
    rewrite(id, "capybara_block", owned);
}
for (let s in interfaces)
    if (s.mode === "ap") updateFilter(s);
if (change.blocked) {
    if (!length(blockedMACs) && !cfg.set("wireless", blockID, "capybara_blocks")) exit(1);
    push(blockedMACs, mac);
    if (length(change.note)) set(blockID, blockNoteKey(mac), change.note);
} else {
    blockedMACs = filter(blockedMACs, value => value !== mac);
    if (length(change.note)) drop(blockID, blockNoteKey(mac));
}
if (length(blockedMACs)) set(blockID, "mac", blockedMACs);
else if (!cfg.delete("wireless", blockID)) exit(1);
` + wifiCommitCode
