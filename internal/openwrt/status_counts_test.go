package openwrt

import (
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
)

func TestStatusCounts(t *testing.T) {
	const empty = `{"ports":{"lo":{}},"stations":[]}`
	const mixed = `{
		"lan":["lan1"], "ports":{"lan1":{"up":true,"wired":true}},
		"stations":[{"mac":"02:00:00:00:00:AB","dev":"ap0"},{"mac":"02:00:00:00:00:ab","dev":"ap1"}],
		"neighbors":"192.168.1.2 dev lan1 lladdr 02:00:00:00:00:01 REACHABLE\n192.168.1.3 dev lan1 lladdr 02:00:00:00:00:02 STALE"
	}`
	for _, tc := range []struct {
		name, wifi, devices   string
		wantWiFi, wantDevices int
	}{
		{"merged devices", "3", mixed, 3, 2},
		{"empty", "0", empty, 0, 0},
		{"wifi unavailable", "", mixed, -1, 2},
		{"devices unavailable", "2", "", 2, -1},
		{"invalid responses", "-1", "{}", -1, -1},
		{"null wifi", "null", empty, -1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			c.run = func(cmd *exec.Cmd) error {
				var out string
				switch cmd.Args[2] {
				case statusWiFiCountCode:
					out = tc.wifi
				case statusDevicesCode:
					out = tc.devices
				default:
					t.Error("unexpected status query")
				}
				if out == "" {
					return errUnavailable
				}
				_, err := io.WriteString(cmd.Stdout, out)
				return err
			}
			check := func(label string, count *int, want int) {
				t.Helper()
				if count == nil {
					if want >= 0 {
						t.Errorf("%s missing, want %d", label, want)
					}
				} else if *count != want || want < 0 {
					t.Errorf("%s = %d, want %d", label, *count, want)
				}
			}
			wifi, devices := c.statusCounts(t.Context())
			check("wifi", wifi, tc.wantWiFi)
			check("devices", devices, tc.wantDevices)
		})
	}
}

func TestStatusWiFiCountUCI(t *testing.T) {
	// 在原有热点之外增加一个停用的双频热点和一个客户端接口.
	const ap = `
config wifi-iface
    option device '%s'
    option mode 'ap'
    option network 'lan'
    option ssid 'Guest'
    option encryption 'psk2'
    option key 'test-only'
    option disabled '1'
`
	config := testRadios + fmt.Sprintf(ap, "radio0") + fmt.Sprintf(ap, "radio1") +
		"config wifi-iface\n option device 'radio0'\n option mode 'sta'\n"
	c := isolatedWireless(t, config, func() error { t.Fatal("unexpected reload"); return nil })
	var count int
	if err := c.runUCIScript(t.Context(), statusWiFiCountCode, nil, &count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}

func TestStatusDevicesScript(t *testing.T) {
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("ucode unavailable")
	}
	// 只提供判断在线所需的数据. hostapd 和 iwinfo 同时上报一台设备.
	const bus = `{
    list: function() { return ["hostapd.ap0"]; },
    call: function(obj, method) {
        if (method == "getNetworkDevices") return {ap0:{wireless:true}};
        if (method == "dump") return {interface:[]};
        if (method == "devices") return {devices:["ap0"]};
        if (method == "get_clients") return {clients:{"02:00:00:00:00:AB":{assoc:true}}};
        if (method == "assoclist") return {results:[{mac:"02:00:00:00:00:ab"}]};
        exit(1);
    }
}`
	script := strings.NewReplacer(
		`require("ubus").connect(null, 1)`, bus,
		`require("uci").cursor()`, `{foreach:function(){}}`,
		`fs.popen("/sbin/ip -4 neigh show; /sbin/ip -6 neigh show", "r")`, "null",
	).Replace(statusDevicesCode)
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		cmd.Path = bin
		return cmd.Run()
	}
	devices, err := c.readDevices(t.Context(), script)
	if err != nil || len(devices) != 1 || devices[0].MAC != "02:00:00:00:00:ab" {
		t.Fatal(devices, err)
	}
}
