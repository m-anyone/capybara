package openwrt

import (
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// 使用固定的 netifd, hostapd 和 iwinfo 返回值. 调用由内存里的替身处理.
const fakeWiFiBus = `
function section(id, radio, ssid, anonymous) {
    return { ".name": id, ".anonymous": anonymous || false, device: radio, ssid };
}
function iface(id, name, ssid, mode) {
    return { section: id, ifname: name, config: { mode: mode || "ap", ssid } };
}
let groups = {
    first: [section("first", "r0", "shared")],
    second: [section("second", "r0", "shared")],
    ambiguous: [section("cfg01", "r0", "shared", true)],
    anon: [section("cfg02", "r0", "guest", true)],
    stale: [section("inactive", "r0", "idle")],
    collision: [section("cfg03", "r0", "common", true)],
    other: [section("cfg04", "r0", "common", true)],
    both: [section("dual0", "r0", "dual"), section("dual1", "r1", "dual")],
    partial: [section("dual0", "r0", "dual"), section("failed", "r1", "lost")],
    empty: [section("empty", "r0", "idle")],
    unknown: [section("missing", "r0", "missing")]
};
let status = {
    r0: { interfaces: [
        iface("second", "ap1", "shared"), iface("first", "ap0", "shared"),
        iface("@wifi-iface[2]", "ap2", "guest"), iface("sta", "station", "guest", "sta"),
        iface("@wifi-iface[5]", "ap1", "common"),
        iface("dual0", "ap3", "dual"), iface("empty", "ap4", "idle")
    ] },
    r1: { interfaces: [iface("dual1", "ap5", "dual"), iface("failed", "ap6", "lost")] }
};
let fakeBus = {
    call: function(obj, method, args) {
        if (obj === "network.wireless" && method === "status") return status;
        if (method === "get_clients") {
            if (obj === "hostapd.ap0") return { clients: {
                "02:00:00:00:00:01": { assoc: true },
                "02:00:00:00:00:02": { assoc: false },
                "02:00:00:00:00:03": { assoc: 0 }
            } };
            if (obj === "hostapd.ap1") return { clients: {
                "02:00:00:00:00:04": { assoc: 1 }, "02:00:00:00:00:05": { assoc: true }
            } };
            if (obj === "hostapd.ap3") return { clients: {
                "02:AA:00:00:00:01": { assoc: true }, "02:AA:00:00:00:02": { assoc: true }
            } };
            if (obj === "hostapd.ap4") return { clients: {} };
        }
        if (obj === "iwinfo" && method === "assoclist") {
            if (args.device === "ap2" || args.device === "ap4")
                return { results: [{ mac: "02:00:00:00:00:06" }] };
            if (args.device === "ap5") return { results: [
                { mac: "02:aa:00:00:00:01" }, { mac: "02:aa:00:00:00:03" }
            ] };
        }
        return null;
    }
};
`

const checkWiFiCounts = `
let ids = ["first","second","ambiguous","anon","both","partial","empty","unknown","disabled","stale","collision","other"];
let config = { networks: map(ids, id => ({ id, disabled: id === "disabled" })) };
function verify(expected) {
    addRuntime(config, wirelessData());
    for (let i = 0; i < length(ids); i++) {
        if (config.networks[i].connected !== expected[i]) {
            printf("unexpected count for %s: %J", ids[i], config.networks[i].connected);
            exit(1);
        }
    }
}
verify([1,2,null,1,3,null,0,null,0,null,null,null]);
fakeBus = null;
verify([null,null,null,null,null,null,null,null,0,null,null,null]);
print("ok");
`

func TestWiFiConnectedScript(t *testing.T) {
	binary, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("ucode unavailable")
	}
	// 只运行计数脚本, 将连接系统总线的唯一入口替换成假数据.
	const connect = `require("ubus").connect(null, 1)`
	code := strings.Replace(wifiClientsCode, connect, "fakeBus", 1)
	if code == wifiClientsCode || strings.Contains(code, "require(") {
		t.Fatal("unexpected ubus call")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-")
	cmd.Stdin = strings.NewReader(fakeWiFiBus + code + checkWiFiCounts)
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("ucode: %v, %s", err, out)
	}
}

// 客户端读取后再编码给浏览器, 确保在线数量, 零台和暂时未知三种状态都能保留.
func TestWiFiConnectedJSON(t *testing.T) {
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		_, err := io.WriteString(cmd.Stdout, `{"radios":[],"networks":[{"connected":7},{"connected":0},{"connected":null}]}`)
		return err
	}
	cfg, err := c.WiFi(t.Context())
	if err != nil || len(cfg.Networks) != 3 {
		t.Fatalf("networks: %v, %v", cfg, err)
	}
	for i, want := range []string{"7", "0", "null"} {
		out, err := json.Marshal(cfg.Networks[i])
		var row map[string]json.RawMessage
		if err != nil || json.Unmarshal(out, &row) != nil || string(row["connected"]) != want {
			t.Errorf("connected: %s, want %s", out, want)
		}
	}
}
