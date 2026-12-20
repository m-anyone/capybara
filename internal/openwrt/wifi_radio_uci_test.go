package openwrt

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// 真实 UCI 游标使用独立配置目录. 替换 netifd 与 iwinfo, 让无射频硬件的虚拟机也能覆盖完整交互.
const radioBus = `
let mockRadio = {
    call: function(obj, method, args) {
        if (obj === "network.wireless") return {
            radio0: { up: true, interfaces: [{ ifname: "phy0-ap0" }] },
            radio1: { up: false }
        };
        if (obj !== "iwinfo") return null;
        if (args.device === "radio1") return method === "info" ?
            {htmodes: ["HT20", "HE80"], channel: 36, htmode: "HE80"} : null;
        if (args.device !== "phy0-ap0") return null;
        if (method === "info") return {
            htmodes: ["HT20","HE20","HE40","VHT80"], hwmodes:["b","g","n","ax"],
            htmode:"HE20", channel:6, txpower:17, txpower_offset:1, key:"sensitive"
        };
        if (method === "freqlist") return {results:[
            {channel: 1, mhz:2412, flags:[]},
            {channel: 5, mhz:2432, flags:[]},
            {channel: 6, mhz:2437, flags:[]},
            {channel:11, mhz:2462, restricted:true},
            {channel:36, mhz:5180}
        ]};
        if (method === "txpowerlist") return {results:[{dbm:10},{dbm:15},{dbm:20}]};
        return null;
    }
};
`

const radioConfig = `
config wifi-device 'radio0'
    option type 'mac80211'
    option band '2g'
    option country 'CN'
    option channel 'auto'
    option htmode 'HE20'
    option custom 'preserve'
config wifi-device 'radio1'
    option band '5g'
    option disabled '1'
    option channel '36'
    option htmode 'HE80'
config wifi-iface 'low'
    option device 'radio0'
    option mode 'ap'
    option network 'lan'
    option ssid 'Home'
    option encryption 'psk2'
    option key 'test-secret'
config wifi-iface 'high'
    option device 'radio1'
    option mode 'ap'
    option network 'lan'
    option ssid 'Home'
    option encryption 'psk2'
    option key 'test-secret'
config wifi-iface 'guest'
    option device 'radio0'
    option mode 'ap'
    option ssid 'Guest'
    option encryption 'none'
`

func TestWiFiRadioUCI(t *testing.T) {
	reloads, fail := 0, false
	c := isolatedWireless(t, radioConfig, func() error {
		reloads++
		if fail {
			fail = false
			return errUnavailable
		}
		return nil
	})
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" {
			cmd.Args[2] = radioBus + strings.ReplaceAll(cmd.Args[2], `require("ubus").connect(null, 1)`, "mockRadio")
		}
		return run(cmd)
	}
	ctx := t.Context()
	read := func() *WiFiRadioSettings {
		t.Helper()
		cfg, err := c.WiFi(ctx)
		if err != nil || len(cfg.Radios) != 2 || len(cfg.Networks) != 3 {
			t.Fatalf("wireless config %v: %v", cfg, err)
		}
		buf, _ := json.Marshal(cfg)
		if strings.Contains(string(buf), "secret") || strings.Contains(string(buf), "sensitive") || strings.Contains(string(buf), "before") {
			t.Fatal("private fields in API")
		}
		other := cfg.Radios[1]
		if !other.Disabled || other.Settings == nil || other.Settings.Channel != "36" ||
			other.Settings.CurrentChannel != nil || other.Settings.HTMode != "HE80" {
			t.Fatal("unexpected secondary radio")
		}
		s := cfg.Radios[0].Settings
		if s == nil || !slices.Equal(s.SSIDs, []string{"Home", "Guest"}) || !slices.Equal(s.Channels, []int{1, 5, 6}) ||
			!slices.Equal(s.Powers, []int{10, 15, 20}) || !slices.Equal(s.HTModes, []string{"HT20", "HE20", "HE40", "NOHT"}) ||
			s.CurrentChannel == nil || *s.CurrentChannel != 6 || s.CurrentPower == nil || *s.CurrentPower != 18 ||
			s.CurrentWidth == nil || *s.CurrentWidth != 20 {
			t.Fatalf("radio settings: %+v", s)
		}
		return s
	}
	s := read()
	if s.Channel != "auto" || s.TXPower != "" {
		t.Fatalf("defaults %+v", s)
	}
	change := WiFiRadioInput{ID: "radio0", Revision: s.Revision, Channel: "1", HTMode: "HE40", TXPower: "15"}
	if err := c.SetWiFiRadio(ctx, change); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWiFiRadio(ctx, change); err != ErrWiFiConflict {
		t.Fatal("accepted stale edit", err)
	}
	s = read()
	if s.Channel != "1" || s.HTMode != "HE40" || s.TXPower != "15" || s.Revision == change.Revision {
		t.Fatal("not saved")
	}
	change.Revision = s.Revision
	if err := c.SetWiFiRadio(ctx, change); err != nil || reloads != 1 {
		t.Fatal("no-op", err, reloads)
	}
	change.TXPower = ""
	fail = true
	if err := c.SetWiFiRadio(ctx, change); err != errUnavailable || reloads != 3 || read().Revision != s.Revision {
		t.Fatal("rollback", err, reloads)
	}
	if err := c.SetWiFiRadio(ctx, change); err != nil || read().TXPower != "" || reloads != 4 {
		t.Fatal("default power", err)
	}
	const verify = wifiCursor + `
if (cfg.get("wireless", "radio0", "txpower") != null ||
    cfg.get("wireless","radio0","custom") !== "preserve" ||
    cfg.get("wireless","radio0","country") !== "CN" ||
    cfg.get("wireless","low","key") !== "test-secret" ||
    cfg.get("wireless","high","network") !== "lan") exit(1);
`
	if err := c.runUCIScript(ctx, verify, nil, nil); err != nil {
		t.Fatal(err)
	}
}
