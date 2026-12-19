package openwrt

import "context"

// 单次核验只返回就绪状态. 同名热点修改密码时, 在 ucode 内核对 netifd 与正式 UCI 的密钥.
const wifiEditRuntimeCode = wifiCursor + wifiClientsCode + `
let target = json(fs.stdin.read("all"));
function editReady() {
    if (length(uci.cursor().changes("wireless"))) return false;
    let owners = filter(networks, n => network(groups[n.id][0]) === target);
    if (length(owners) !== 1 || !owners[0].gateway || !owners[0].canToggle) return false;
    let group = groups[owners[0].id], live = wirelessData(), status = live.status;
    if (!live.bus || type(status) !== "object") return false;
    let verified = {};
    for (let s in group) {
        let radio = status[s.device];
        if (!radio || radio.pending) return false;
        let iface = apInterface(status, s);
        if (inactive(s)) {
            if (iface?.ifname) return false;
            continue;
        }
        if (!radio.up || radio.disabled || radio.retry_setup_failed || !iface?.ifname) return false;
        let conf = iface.config, dev = iface.ifname;
        let auth = split(s.encryption || "none", "+")[0];
        if (index(["psk", "psk2", "psk-mixed", "sae", "sae-mixed"], auth) >= 0 && !s.key) return false;
        if (network(conf) !== target || (conf.encryption || "none") !== (s.encryption || "none") ||
            conf.key !== s.key || verified[dev]) return false;
        let ap = live.bus.call("hostapd." + dev, "get_status", {});
        if (ap?.status !== "ENABLED" || ap.ssid !== s.ssid || ap.dfs?.cac_active) return false;
        verified[dev] = s.device;
    }
    // 缩减频段或停用时, 旧接口也须离开原网段. 扫描所有射频, 防止遗漏仍在使用旧凭据的接口.
    for (let dev in keys(devices))
        if (!status[dev]) return false;
    for (let id, radio in status) {
        if (radio.pending || type(radio.interfaces) !== "array") return false;
        for (let iface in radio.interfaces) {
            let links = iface.config?.network;
            let names = type(links) === "array" ? links : split(links || "", /[ \t]+/);
            if (index(names, target) < 0) continue;
            if (radio.disabled && !radio.up && !iface.ifname) continue;
            if (!iface.ifname || verified[iface.ifname] !== id) return false;
            verified[iface.ifname] = null;
        }
    }
    return true;
}
let ready = false;
try { ready = editReady(); } catch (e) {}
printf("%J", ready);
`

func (c *Client) verifyWiFiEditRuntime(ctx context.Context, name string) error {
	if !wifiManagedName.MatchString(name) {
		return ErrWiFiConflict
	}
	var ready bool
	if err := c.runUCIScript(ctx, wifiEditRuntimeCode, name, &ready); err != nil {
		return err
	}
	if !ready {
		return errUnavailable
	}
	return nil
}
