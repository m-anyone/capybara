package openwrt

// 字段按最终频段和凭据一起校验. 空密码在路由器内沿用原密钥, 仅在认证方式变更时调整 PMF.
const wifiEditCode = `
    function credentials() {
        let password = req.edit?.password || req.add?.password;
        let encryption = req.edit?.encryption || req.add?.encryption;
        if (!password && !encryption) return {};
        let old = ap?.encryption || "none", six = devices[item.radio].band === "6g";
        // 新建开放热点时只写入认证方式. 6 GHz 仍要求 WPA3.
        if (encryption === "none") {
            if (!req.add || six || password) done("invalid");
            return {encryption};
        }
        if (old !== "none" && index(["psk","psk2","psk-mixed","sae","sae-mixed"], split(old, "+")[0]) < 0)
            done("invalid");
        if (old === "none") {
            if (!password) done("invalid");
            if (!encryption) encryption = six ? "sae" : "psk2";
        }
        if (six && split(encryption || old, "+")[0] !== "sae") done("invalid");
        let fields = {};
        if (password && password !== ap?.key) fields.key = password;
        if (encryption && encryption !== old) {
            if (!password && (type(ap.key) !== "string" || !match(ap.key, /^[ -~]{8,63}$/))) done("invalid");
            fields.encryption = encryption;
            fields.ieee80211w = encryption === "sae" ? "2" : encryption === "sae-mixed" ? "1" : null;
        }
        return fields;
    }

    let fields = credentials(), ssid = req.edit?.newSSID || item.ssid;
    let rename = ap && ssid !== ap.ssid;
    if (req.add || rename) fields.ssid = ssid;
    let power = ap && off !== inactive(ap);
    if (power) fields.disabled = off ? "1" : "0";
    if (req.bands && !byID[item.id]) done("conflict");
    if (req.toggle && !managed(ap)) done("conflict");
    for (let dev in wanted) if (!devices[dev]) done("conflict");
    if (length(wanted) === 2 && !dual(wanted[0], wanted[1])) done("invalid");
    if (req.bands && index(["2g","5g"], devices[wanted[0]].band) < 0) done("invalid");

    // 仅核对最终保留或新增的频段. 同时改名和迁移时, 已移出的频段可有同名热点.
    let keep = [], extra = [], missing = [];
    for (let s in group) push(index(wanted, s.device) < 0 ? extra : keep, s);
    for (let dev in wanted) {
        let member = filter(keep, s => s.device === dev)[0];
        if (!member) push(missing, dev);
        if (!off && (!member || power)) checkRadio(dev, member ? member[".name"] : null);
        if (!member || rename)
            for (let s in interfaces)
                if (s.device === dev && s.mode === "ap" && s.ssid === ssid) done("conflict");
    }
    if (power && !off && current) {
        // 恢复同一分组中原先仅一侧启用的热点时, 另一侧也属于当前网段.
        let peers = ap.capybara_group && byID[item.id] ? candidates[groupSignature(ap, false)] : null;
        let pair = length(group) === 1 && length(peers) === 1 && dual(ap.device, peers[0].device);
        if (referenced(cfg, current, pair ? [ap, peers[0]] : group)) done("conflict");
    }
    if (req.add || req.toggle) {
        verifyTarget();
        if (!current) fields.network = target;
    }
    if (!length(keys(fields)) && !length(missing) && !length(extra)) {
        if (preview) reportPlan();
        done("same");
    }

    // 为扩展后的双频接口分配相同标记. 旧版独立同名热点编辑后继续独立管理.
    let tag = ap?.capybara_group;
    if (!tag && length(missing)) tag = newGroupID();
    if (!tag && length(wanted) === 1)
        for (let s in interfaces)
            if (s.mode === "ap" && s.ssid === ssid && !s.capybara_group && dual(wanted[0], s.device)) {
                tag = newGroupID();
                break;
            }

    // 优先复用原配置段. 扩展频段时仅复制普通 AP 所需的字段, 再覆盖本次变更.
    function writeAP(s, dev) {
        let id = s ? s[".name"] : cfg.add("wireless", "wifi-iface");
        if (!id) exit(1);
        let values = { ...fields };
        if (!s) {
            if (blockedMACs == null) done("conflict");
            if (length(blockedMACs)) values = { ...values, ...newBlockOptions(blockedMACs) };
            values.mode = "ap";
            if (ap)
                for (let key in ["ssid", "network", "key", "encryption", "ieee80211w"])
                    if (!(key in values) && ap[key] != null) values[key] = key === "network" ? network(ap) : ap[key];
        }
        if (!s || s.device !== dev) {
            values.device = dev;
            if (off) values.disabled = "1";
        }
        if (tag && s?.capybara_group !== tag) values.capybara_group = tag;
        if (!off && devices[dev].disabled) set(dev, "disabled", "0");
        for (let key, value in values) {
            if (value != null) set(id, key, value);
            else if (s && s[key] != null && !cfg.delete("wireless", id, key)) exit(1);
        }
    }
    for (let s in keep) writeAP(s, s.device);
    for (let dev in missing) writeAP(shift(extra), dev);
    for (let s in extra) remove(s);
`
