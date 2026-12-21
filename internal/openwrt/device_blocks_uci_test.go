package openwrt

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 在隔离的正式配置上模拟 netifd 重载. UCI 提交, 回读和运行状态判断均使用生产脚本.
func blockRuntime(c *Client, modify string) {
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == wifiReloadStatusCode {
			const fixture = `
let runtime = {}, aps = {}, clients = {};
for (let s in interfaces) {
    if (s.mode !== "ap" || inactive(s)) continue;
    let name = s[".name"], dev = "phy-" + name;
    runtime[s.device] ??= {up:true,interfaces:[]};
    push(runtime[s.device].interfaces, {section:name,ifname:dev,
        config:{mode:"ap",ssid:s.ssid,macfilter:s.macfilter,maclist:s.maclist}});
    aps["hostapd." + dev] = {status:"ENABLED",ssid:s.ssid};
}
let mock = {call:function(obj, method, args) {
    if (method === "status") return runtime;
    if (method === "get_status") return aps[obj];
    if (method === "get_clients") return {clients};
    return null;
}};
`
			cmd.Args[2] = strings.ReplaceAll(strings.Replace(cmd.Args[2], "function reloadState() {",
				"function reloadState() {\n"+fixture+modify+"\n", 1), `require("ubus").connect(null, 1)`, "mock")
		}
		return run(cmd)
	}
}

func TestDeviceBlockUCI(t *testing.T) {
	const custom = `
config wifi-iface 'visitor'
    option device 'radio0'
    option mode 'ap'
    option ssid 'Visitor'
    option macfilter 'deny'
    list maclist '02:00:00:00:00:AB'
    list maclist '02:00:00:00:00:FF'
config wifi-iface 'uplink'
    option device 'radio1'
    option mode 'sta'
    option ssid 'Other'
    option macfilter 'allow'
    list maclist '02:00:00:00:00:CC'
`
	reloads := 0
	dual := strings.ReplaceAll(radioConfig, "option disabled '1'", "")
	c := isolatedWireless(t, dual+custom, func() error { reloads++; return nil })
	blockRuntime(c, "")
	ctx := t.Context()
	check := func(mac string, block bool, want error, expected ...DeviceBlock) {
		t.Helper()
		list, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: mac}, !block, block)
		if !errors.Is(err, want) || !slices.Equal(list, expected) {
			t.Fatalf("%s blocked=%v, list=%v, err=%v", mac, block, list, err)
		}
		checkPendingWiFi(t, c, "")
	}
	phone, laptop := DeviceBlock{MAC: blockMAC}, DeviceBlock{MAC: blockOther}
	check(strings.ToUpper(blockMAC), true, nil, phone)
	check(blockMAC, true, ErrDeviceBlockChanged, phone)
	check(blockOther, true, nil, phone, laptop)
	if reloads != 2 {
		t.Fatal("stale request reloaded wireless")
	}
	// 新建客户端从磁盘读取名单, 设备离线后仍可查询.
	restart := &Client{wifiRoot: c.wifiRoot, run: c.run}
	if rows, err := restart.DeviceBlocks(ctx); err != nil || !slices.Equal(rows, []DeviceBlock{phone, laptop}) {
		t.Fatal(rows, err)
	}
	const verify = wifiCursor + `
let active = json(fs.stdin.read("all"));
let home = networks[0], visitor = cfg.get_all("wireless","visitor"), sta = cfg.get_all("wireless","uplink");
let ok = home.secondary === "radio1" && home.canChangeBands && length(networks) === 3 &&
    sta.macfilter === "allow" && join(",",sta.maclist) === "02:00:00:00:00:CC" &&
    visitor.macfilter === "deny" && join(",",visitor.maclist) ===
        "02:00:00:00:00:AB,02:00:00:00:00:FF" + (active ? ",02:00:00:00:00:cd" : "");
for (let id in ["low","high","guest"]) {
    let s = cfg.get_all("wireless",id);
    if (active) {
        if (s.macfilter !== "deny" || join(",",s.maclist) !== "02:00:00:00:00:ab,02:00:00:00:00:cd") ok = false;
    } else if (s.macfilter || s.maclist || s.capybara_macfilter || s.capybara_block) ok = false;
}
printf("%J", ok);
`
	for _, active := range []bool{true, false} {
		if !active {
			check(blockMAC, false, nil, laptop)
			check(blockMAC, false, ErrDeviceBlockChanged, laptop)
			check(blockOther, false, nil)
		}
		var ok bool
		if err := c.runUCIScript(ctx, verify, active, &ok); err != nil || !ok {
			t.Fatalf("active=%v: %v", active, err)
		}
	}
	if reloads != 4 || strings.Contains(blockConfig(t, c), "capybara_") {
		t.Fatal("failed to clean up managed rules")
	}
}

func blockConfig(t *testing.T, c *Client) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.wifiRoot, "etc/config/wireless"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestDeviceBlockUCIPreserveCustom(t *testing.T) {
	for _, options := range []string{
		"option macfilter 'allow'\n list maclist '02:00:00:00:00:cc'",
		"list maclist '02:00:00:00:00:cc'",
		"option macfilter 'deny'\n option macfile '/tmp/example'",
		"list hostapd_bss_options 'macaddr_acl=2'",
		"option hostapd_bss_options 'deny_mac_file=/tmp/file'",
		"config other 'capybara_device_blocks'\n option value 'keep'",
	} {
		raw := radioConfig + " " + options + "\n"
		c := isolatedWireless(t, raw, func() error { t.Fatal("unexpected reload"); return nil })
		if _, err := c.SetDeviceBlocked(t.Context(), DeviceBlock{MAC: blockMAC}, false, true); err != ErrDeviceBlockUnsupported {
			t.Fatalf("options=%s: %v", options, err)
		}
		if blockConfig(t, c) != raw {
			t.Fatal("partial change")
		}
		checkPendingWiFi(t, c, "")
	}
}

func TestDeviceBlockUCIRestoreDisabled(t *testing.T) {
	c := isolatedWireless(t, testRadios+" option macfilter 'disable'\n", func() error { return nil })
	blockRuntime(c, "")
	for _, block := range []bool{true, false} {
		if _, err := c.SetDeviceBlocked(t.Context(), DeviceBlock{MAC: blockMAC}, !block, block); err != nil {
			t.Fatal(err)
		}
	}
	if raw := blockConfig(t, c); !strings.Contains(raw, "option macfilter 'disable'") ||
		strings.Contains(raw, "maclist") || strings.Contains(raw, "capybara_") {
		t.Fatal("lost original filter setting")
	}
}

func TestDeviceBlockUCIRollback(t *testing.T) {
	reloads := 0
	c := isolatedWireless(t, radioConfig, func() error {
		reloads++
		if reloads == 1 {
			return errUnavailable
		}
		return nil
	})
	if _, err := c.SetDeviceBlocked(t.Context(), DeviceBlock{MAC: blockMAC}, false, true); err != errUnavailable ||
		reloads != 2 || blockConfig(t, c) != radioConfig {
		t.Fatal("failed to restore wireless", err, reloads)
	}
	checkPendingWiFi(t, c, "")
}

func TestDeviceBlockUCIHotspotChanges(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	ctx := t.Context()
	c, _ := newPowerWiFiEdit(t)
	blockRuntime(c, "")
	ref := powerWiFiRef(t, c)
	if _, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: blockMAC}, false, true); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteWiFi(ctx, ref); err != nil {
		t.Fatal(err)
	}
	// 最后一个热点被移除后仍保留名单. 重新建单频热点再扩频, 两侧都继承拉黑规则.
	if list, err := c.DeviceBlocks(ctx); err != nil || !slices.Equal(list, []DeviceBlock{{MAC: blockMAC}}) ||
		strings.Contains(blockConfig(t, c), "wifi-iface") {
		t.Fatal(list, err)
	}
	if err := c.AddWiFi(ctx, exampleWiFi()); err != nil {
		t.Fatal(err)
	}
	var rows []WiFiNetwork
	if err := c.runUCIScript(ctx, wifiCursor+`printf("%J",networks);`, nil, &rows); err != nil ||
		len(rows) != 1 || !rows[0].CanChangeBands {
		t.Fatal(rows, err)
	}
	if err := c.SetWiFiBands(ctx, testWiFiRef(rows[0]), []string{"radio0", "radio1"}); err != nil {
		t.Fatal(err)
	}
	if ap := powerWiFiAP(t, c); !ap.CanChangeBands || !ap.CanToggle ||
		strings.Count(blockConfig(t, c), "list maclist '"+blockMAC+"'") != 2 {
		t.Fatal(ap)
	}
	if _, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: blockMAC}, true, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(blockConfig(t, c), "macfilter") || !powerWiFiAP(t, c).CanChangeBands {
		t.Fatal("failed to release both bands")
	}
}

func TestDeviceBlockUCIGuard(t *testing.T) {
	c, _, _, ready := waitingWiFiEdit(t)
	write := func() error {
		_, err := c.SetDeviceBlocked(t.Context(), DeviceBlock{MAC: blockMAC}, false, true)
		return err
	}
	if err := write(); err != ErrWiFiEditPending {
		t.Fatal(err)
	}
	checkPendingWiFi(t, c, "edit")
	ready()
	if err := write(); err != ErrWiFiEditRecovered {
		t.Fatal(err)
	}
	checkPendingWiFi(t, c, "")
	blockRuntime(c, "")
	if err := write(); err != nil {
		t.Fatal(err)
	}
	checkPendingWiFi(t, c, "")
}

func TestDeviceBlockUCINotes(t *testing.T) {
	reloads := 0
	c := isolatedWireless(t, radioConfig, func() error { reloads++; return nil })
	blockRuntime(c, "")
	ctx := t.Context()
	phone := DeviceBlock{MAC: blockMAC, Note: blockNote}
	other := DeviceBlock{MAC: blockOther, Note: strings.Repeat("屏", 64)}
	updated := DeviceBlock{MAC: blockMAC, Note: "新备注"}
	change := func(item DeviceBlock, block bool, want error, expected ...DeviceBlock) {
		t.Helper()
		got, err := c.SetDeviceBlocked(ctx, item, !block, block)
		if !errors.Is(err, want) || !slices.Equal(got, expected) {
			t.Fatalf("got %+v, err=%v", got, err)
		}
	}
	change(phone, true, nil, phone)
	change(other, true, nil, phone, other)
	// 模拟另一端取消后重新拉黑同一个 MAC, 原弹窗只能读到新备注并重新确认.
	change(phone, false, nil, other)
	change(updated, true, nil, other, updated)
	change(phone, false, ErrDeviceBlockChanged, other, updated)
	if reloads != 4 {
		t.Fatal("stale note caused reload")
	}
	change(updated, false, nil, other)
	if strings.Contains(blockConfig(t, c), "新备注") {
		t.Fatal("left a stale note")
	}
	change(other, false, nil)
	if strings.Contains(blockConfig(t, c), "capybara_") {
		t.Fatal("left block metadata")
	}
}
