package openwrt

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWiFiReloadInterruptedTwiceUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	c := powerWiFiClient(t, "", "")
	cutWiFiProcess(t, c.wifiRoot, "disable", "wireless")
	checkPendingWiFi(t, c, "reload")
	cutWiFiProcess(t, c.wifiRoot, "recover", "reload")
	checkPendingWiFi(t, c, "reload")
	boot := powerWiFiClient(t, c.wifiRoot, "")
	run := boot.run
	reloaded := false
	boot.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/sbin/wifi" {
			reloaded = true
			return nil
		}
		if cmd.Args[2] != wifiReloadStatusCode {
			t.Fatal("unexpected change during recovery")
		}
		modify := `low.config.network=["lan"];low.config.ssid="IoT";first.ssid="IoT";`
		if reloaded {
			modify = "runtime.radio0.interfaces=[];"
		}
		cmd.Args[2] = wifiEditBus + modify + "\n" + strings.ReplaceAll(cmd.Args[2], `require("ubus").connect(null, 1)`, "editBus")
		return run(cmd)
	}
	if boot.RecoverWiFi(t.Context()) != WiFiRecovered || !reloaded {
		t.Fatal("skipped stale AP")
	}
	checkPendingWiFi(t, boot, "")
	if b, err := os.ReadFile(filepath.Join(c.wifiRoot, "etc/config/wireless")); err != nil || strings.Count(string(b), "option disabled '1'") != 2 {
		t.Fatal("lost committed disable", err)
	}
}

// 由真实 UCI 读取隔离目录, netifd 与 hostapd 各自提供独立的运行值.
func TestWiFiReloadRuntimeUCI(t *testing.T) {
	dual, _, _ := strings.Cut(radioConfig, "config wifi-iface 'guest'")
	dual = strings.NewReplacer("option disabled '1'", "", "option network 'lan'", "option network 'cbw1234abcd'").Replace(dual)
	off := strings.ReplaceAll(dual, "option mode 'ap'", "option mode 'ap'\n    option disabled '1'")
	single, _, _ := strings.Cut(dual, "config wifi-iface 'high'")
	guest := single + "\nconfig wifi-iface 'guest'\n    option device 'radio0'\n    option mode 'ap'\n    option ssid 'Guest'\n"
	both := wifiReloadScope{Section: "low", Radios: []string{"radio0", "radio1"}}
	device := wifiReloadScope{Radios: []string{"radio0"}}
	for _, tc := range []struct {
		name, wireless, modify, want string
		scope                        wifiReloadScope
	}{
		{"ready", dual, "", "ready", both},
		{"previous key", dual, `high.config.key="previous";`, "stale", both},
		{"previously open", dual, `high.config.key=null;high.config.encryption="none";`, "stale", both},
		{"unreported interface", dual, "high.config=null;", "waiting", both},
		{"unreported key", dual, "high.config.key=null;", "waiting", both},
		{"incomplete hostapd", dual, "first.ssid=null;", "waiting", both},
		{"unrelated AP", guest, `runtime.radio1.interfaces=[];push(runtime.radio0.interfaces,vif("guest"));`, "ready", both},
		{"unrelated AP down", guest, "runtime.radio1.interfaces=[];", "ready", both},
		{"previous hostapd", dual, `first.ssid="Previous";`, "stale", both},
		{"missing band", dual, "runtime.radio1.interfaces=[];", "stale", both},
		{"dfs", dual, "second.dfs={cac_active:true};", "waiting", both},
		{"pending", dual, "runtime.radio0.pending=true;", "waiting", both},
		{"gone", single, "runtime.radio1.interfaces=[];", "ready", both},
		{"lingering", single, "", "stale", both},
		{"disabled", off, "runtime.radio0.interfaces=[];runtime.radio1.interfaces=[];", "ready", both},
		{"still active", off, "", "stale", both},
		{"radio settings", dual, `runtime.radio0.config={channel:0,htmode:"HE20"};`, "ready", device},
		{"missing radio settings", dual, "", "waiting", device},
		{"missing mode", dual, "runtime.radio0.config={channel:0};", "waiting", device},
		{"disabled radio", radioConfig, "runtime.radio1={disabled:true,up:false,retry_setup_failed:true};", "ready", wifiReloadScope{Radios: []string{"radio1"}}},
		{"wrong power", dual, `runtime.radio0.config={channel:0,htmode:"HE20",txpower:12};`, "stale", device},
		{"wrong channel", dual, `runtime.radio0.config={channel:11,htmode:"HE20"};`, "stale", device},
		{"wrong mode", dual, `runtime.radio0.config={channel:"auto",htmode:"HE40"};`, "stale", device},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := isolatedWireless(t, tc.wireless, func() error { return errors.New("unexpected reload") })
			run := c.run
			c.run = func(cmd *exec.Cmd) error {
				cmd.Args[2] = wifiEditBus + tc.modify + "\n" + strings.ReplaceAll(cmd.Args[2], `require("ubus").connect(null, 1)`, "editBus")
				return run(cmd)
			}
			var got string
			if err := c.runUCIScript(t.Context(), wifiReloadStatusCode, tc.scope, &got); err != nil || got != tc.want {
				t.Fatalf("state=%q, err=%v", got, err)
			}
		})
	}
}
