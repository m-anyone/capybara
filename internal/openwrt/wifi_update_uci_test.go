package openwrt

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWiFiUpdateUCISharedNetwork(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	// 隔离的共享热点一次迁移网段, 修改凭据和启用状态. 读回无线与防火墙的实际配置.
	c := powerWiFiClient(t, "", "")
	off := false
	update := WiFiUpdate{
		NewSSID: "Guest", Password: "guest-example", Encryption: "sae-mixed", Enabled: &off,
		Access: &WiFiUpdateAccess{Admin: true, ExpectedAccess: WiFiAccessSnapshot{Internet: true}},
	}
	if err := c.UpdateWiFi(t.Context(), WiFiRef{ID: "iot", Radio: "radio0", SSID: "IoT"}, update); err != nil {
		t.Fatal(err)
	}
	checkPendingWiFi(t, c, "")
	var rows []WiFiNetwork
	if err := c.runUCIScript(t.Context(), wifiCursor+`printf("%J", networks);`, nil, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Gateway == "" || rows[0].SSID != "Guest" || rows[0].Encryption != "sae-mixed" ||
		!rows[0].Disabled || !rows[0].Admin || rows[0].LAN || rows[0].Internet {
		t.Fatalf("unexpected update: %+v", rows)
	}
}

func TestWiFiUpdateUCI(t *testing.T) {
	const home = `
config wifi-iface 'home'
    option device 'radio0'
    option mode 'ap'
    option network 'cbw1234abcd'
    option ssid 'Home'
    option encryption 'psk2'
    option key 'keep-this-key'
`
	reloads, fail := 0, false
	c := isolatedWireless(t, testRadios+home, func() error {
		reloads++
		if fail {
			fail = false
			return errUnavailable
		}
		return nil
	})
	ctx := t.Context()
	ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "Home"}
	off := false
	update := WiFiUpdate{NewSSID: "IoT", Encryption: "sae", Enabled: &off, Radios: []string{"radio0", "radio1"}}
	if err := c.UpdateWiFi(ctx, ref, update); err != ErrWiFiConflict {
		t.Fatalf("expected name conflict: %v", err)
	}
	update.NewSSID = "Guest"
	if err := c.UpdateWiFi(ctx, ref, update); err != nil {
		t.Fatal(err)
	}

	// 真实密钥仅在隔离 UCI 内参与比对. 新频段继承原密钥和网段, 同时应用新的加密与启停设置.
	const verify = wifiCursor + `
let isDual = json(fs.stdin.read("all")), n = networks[1];
let members = groups[n.id], ok = true;
for (let s in members) {
    if (s.key !== (isDual ? "keep-this-key" : "replacement") || s.ieee80211w !== (isDual ? "2" : null))
        ok = false;
}
printf("%J", ok && length(networks) === 2 && networks[0].id === "iot" && !networks[0].disabled &&
    n.gateway === "192.168.240.1" && n.disabled === isDual && devices.radio1.disabled === isDual &&
    n.ssid === (isDual ? "Guest" : "IoT") && n.encryption === (isDual ? "sae" : "psk2") &&
    n.radio === (isDual ? "radio0" : "radio1") && length(members) === (isDual ? 2 : 1));
`
	check := func(dual bool, count int) {
		t.Helper()
		var ok bool
		if err := c.runUCIScript(ctx, verify, dual, &ok); err != nil || !ok || reloads != count {
			t.Fatalf("dual=%v, reloads=%d, err=%v", dual, reloads, err)
		}
	}
	check(true, 1)
	ref.SSID, ref.Secondary = update.NewSSID, "radio1"
	if err := c.UpdateWiFi(ctx, ref, update); err != nil {
		t.Fatal(err)
	}
	check(true, 1)
	// 同时释放 radio0 和改名时, 仅 radio1 上的名称冲突会阻止保存.
	on := true
	update = WiFiUpdate{NewSSID: "IoT", Password: "replacement", Encryption: "psk2", Enabled: &on, Radios: []string{"radio1"}}
	fail = true
	if err := c.UpdateWiFi(ctx, ref, update); err != errUnavailable {
		t.Fatalf("rollback: %v", err)
	}
	check(true, 3)
	if err := c.UpdateWiFi(ctx, ref, update); err != nil {
		t.Fatal(err)
	}
	check(false, 4)
}

func TestWiFiUpdateUCIAuthentication(t *testing.T) {
	const networks = `
config wifi-device 'radio6'
    option band '6g'
config wifi-iface 'six'
    option mode 'ap'
    option device 'radio6'
    option ssid 'Six'
    option encryption 'none'
config wifi-iface 'custom'
    option mode 'ap'
    option device 'radio0'
    option ssid 'Staff'
    option encryption 'wpa2'
    option auth_server '192.168.1.2'
config wifi-iface 'legacy'
    option mode 'ap'
    option device 'radio0'
    option ssid 'Legacy'
    option encryption 'psk2'
    option key 'HEXKEY'
`
	c := isolatedWireless(t, testRadios+strings.Replace(networks, "HEXKEY", strings.Repeat("a", 64), 1), func() error { return nil })
	ctx := t.Context()
	six := WiFiRef{ID: "six", Radio: "radio6", SSID: "Six"}
	custom := WiFiRef{ID: "custom", Radio: "radio0", SSID: "Staff"}
	for _, tc := range []struct {
		ref    WiFiRef
		update WiFiUpdate
	}{
		{six, WiFiUpdate{Encryption: "psk2", Password: "new-example"}},
		{six, WiFiUpdate{Encryption: "sae"}},
		{custom, WiFiUpdate{Encryption: "sae", Password: "new-example"}},
		{WiFiRef{ID: "legacy", Radio: "radio0", SSID: "Legacy"}, WiFiUpdate{Encryption: "sae-mixed"}},
	} {
		if err := c.UpdateWiFi(ctx, tc.ref, tc.update); err != ErrInvalidWiFi {
			t.Fatalf("expected invalid authentication: %v", err)
		}
	}
	if err := c.UpdateWiFi(ctx, six, WiFiUpdate{Password: "new-example"}); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateWiFi(ctx, custom, WiFiUpdate{NewSSID: "Office"}); err != nil {
		t.Fatal(err)
	}
	const verify = wifiCursor + `
let six = groups.six[0], custom = groups.custom[0];
printf("%J", six.encryption === "sae" && six.ieee80211w === "2" && six.key === "new-example" &&
    custom.ssid === "Office" && custom.encryption === "wpa2" && custom.auth_server === "192.168.1.2");
`
	var ok bool
	if err := c.runUCIScript(ctx, verify, nil, &ok); err != nil || !ok {
		t.Fatalf("unexpected authentication: %v", err)
	}
}
