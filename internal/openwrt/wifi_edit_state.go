package openwrt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
)

// 只比较本热点的配置和所用网卡. UCI 提交可能重排选项或重新分配匿名段 ID,
// 将字段按名称排序, 接口按设备排序. 密码只参与进程内的比较.
const wifiEditSnapshotCode = `
function editSnapshot(name) {
    let members = [];
    function options(s) {
        let values = [];
        for (let key in sort(keys(s)))
            if (substr(key, 0, 1) !== ".") push(values, [key, s[key]]);
        return values;
    }
    cfg.foreach("wireless", "wifi-iface", function(s) {
        if (network(s) !== name) return;
        let radio = cfg.get_all("wireless", s.device);
        if (!radio) exit(1);
        push(members, sprintf("%J", [options(s), options(radio)]));
    });
    return length(members) ? sprintf("%J", sort(members)) : "";
}
`

const wifiEditStateCode = wifiCursor + wifiEditSnapshotCode + `
let name = json(fs.stdin.read("all"));
let owners = filter(networks, n => network(groups[n.id][0]) === name);
if (length(owners) !== 1 || !owners[0].canToggle || !owners[0].gateway ||
    (cfg.get_all("firewall", name + "_limit") && !owners[0].limit)) {
    print('{"conflict":true}');
    exit(0);
}
for (let pkg in ["wireless", "network", "dhcp", "firewall"])
    if (length(uci.cursor().changes(pkg))) exit(1);
printf("%J", {zone:policy(name), snapshot:editSnapshot(name), wireless:b64enc(source)});
`

type wifiEditState struct {
	Zone     wifiZone `json:"zone"`
	Snapshot string   `json:"snapshot"`
	Wireless string   `json:"wireless"`
	Conflict bool     `json:"conflict"`
}

func editDigest(snapshot string) string {
	sum := sha256.Sum256([]byte(snapshot))
	return hex.EncodeToString(sum[:])
}

// 新旧策略的交集同时约束公网, 有线 LAN 以及管理页和 SSH. 一项收紧和另一项放宽可以同时发生.
func (j wifiJournal) restricted() wifiZone {
	old, next := j.Zone, j.Edit.Target
	// 仅限速变化时直接提交并核对防火墙, 停用的热点也可调整或取消限速.
	limited := old
	limited.Limit = next.Limit
	if j.Edit.Before == j.Edit.After && limited == next {
		return next
	}
	old.LAN = old.LAN && next.LAN
	old.Admin = old.Admin && next.Admin
	old.Internet = old.Internet && next.Internet
	old.Limit.Upload = restrictedRate(old.Limit.Upload, next.Limit.Upload)
	old.Limit.Download = restrictedRate(old.Limit.Download, next.Limit.Download)
	return old
}

func (c *Client) readWiFiEdit(ctx context.Context, j wifiJournal) (wifiEditState, error) {
	var state wifiEditState
	if err := c.runUCIScript(ctx, wifiEditStateCode, j.Name, &state); err != nil {
		return state, err
	}
	if state.Conflict {
		return state, ErrWiFiConflict
	}
	if state.Snapshot == "" || state.Wireless == "" {
		return state, errResponse
	}
	if state.Zone != j.Zone && state.Zone != j.restricted() && state.Zone != j.Edit.Target {
		return state, ErrWiFiConflict
	}
	state.Snapshot = editDigest(state.Snapshot)
	if state.Snapshot != j.Edit.Before && state.Snapshot != j.Edit.After {
		return state, ErrWiFiConflict
	}
	return state, nil
}
