package openwrt

import (
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
)

func TestWiFiEditRuntime(t *testing.T) {
	c := testClient(t)
	if err := c.verifyWiFiEditRuntime(t.Context(), "lan"); err != ErrWiFiConflict {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		reply string
		want  error
	}{{"true", nil}, {"false", errUnavailable}, {"null", errUnavailable}, {"{}", errResponse}} {
		c.run = func(cmd *exec.Cmd) error {
			var name string
			if cmd.Path != "/usr/bin/ucode" || cmd.Args[2] != wifiEditRuntimeCode ||
				json.NewDecoder(cmd.Stdin).Decode(&name) != nil || name != testWiFiName {
				t.Fatal("expected a fixed script and a managed network name")
			}
			_, err := io.WriteString(cmd.Stdout, tc.reply)
			return err
		}
		if err := c.verifyWiFiEditRuntime(t.Context(), testWiFiName); !errors.Is(err, tc.want) {
			t.Fatalf("response %s: %v", tc.reply, err)
		}
	}
}

// 保留真实 UCI 的读回流程. 两个频段由测试独立提供 netifd 配置和 hostapd 状态.
const wifiEditBus = `
function vif(id) {
    return {section:id,ifname:"phy-"+id,config:{
        mode:"ap",network:["cbw1234abcd"],ssid:"Home",key:"test-secret",encryption:"psk2"
    }};
}
let low = vif("low"), high = vif("high");
let runtime = {radio0:{up:true,interfaces:[low]},radio1:{up:true,interfaces:[high]}};
let first = {status:"ENABLED",ssid:"Home"}, second = {status:"ENABLED",ssid:"Home"};
let editBus = {
    call: function(obj, method, args) {
        if (obj === "network.wireless" && method === "status") return runtime;
        if (method === "get_status") {
            if (obj === "hostapd.phy-low") return first;
            if (obj === "hostapd.phy-high") return second;
        }
        return null;
    }
};
`

func TestWiFiEditRuntimeUCI(t *testing.T) {
	dual := strings.NewReplacer("option disabled '1'", "", "option network 'lan'", "option network 'cbw1234abcd'").Replace(radioConfig)
	off := strings.ReplaceAll(dual, "option mode 'ap'", "option mode 'ap'\n    option disabled '1'")
	single, _, _ := strings.Cut(dual, "config wifi-iface 'high'")
	split := strings.Replace(dual, "option key 'test-secret'", "option key 'other-key'", 1)
	for _, tc := range []struct {
		name, uci, modify string
		want              bool
	}{
		{"both running", dual, "", true},
		{"anonymous interface", strings.Replace(dual, "wifi-iface 'low'", "wifi-iface", 1), `low.section="@wifi-iface[0]";`, true},
		{"duplicate interface", dual, `push(runtime.radio0.interfaces,vif("low"));`, false},
		{"wrong key", dual, `high.config.key="previous";`, false},
		{"missing key", dual, "high.config.key=null;", false},
		{"stale encryption", dual, `low.config.encryption="sae";`, false},
		{"wrong network", dual, `high.config.network=["lan"];`, false},
		{"pending", dual, `runtime.radio0.pending=true;`, false},
		{"failed", dual, `runtime.radio1.retry_setup_failed=true;`, false},
		{"dfs", dual, `second.dfs={cac_active:true};`, false},
		{"inactive", dual, `second.status="DISABLED";`, false},
		{"stale hostapd", dual, `second.ssid="Previous";`, false},
		{"missing hostapd", dual, `second=null;`, false},
		{"one missing", dual, `runtime.radio1.interfaces=[];`, false},
		{"two groups", split, "", false},
		{"removed band active", single, "", false},
		{"removed band gone", single, `runtime.radio1.interfaces=[];`, true},
		{"still running", off, "", false},
		{"both stopped", off, `runtime.radio0.interfaces=[]; runtime.radio1.interfaces=[];`, true},
		{"unknown", off, "runtime={};", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := isolatedWireless(t, tc.uci, func() error { t.Fatal("unexpected reload"); return nil })
			run := c.run
			c.run = func(cmd *exec.Cmd) error {
				cmd.Args[2] = wifiEditBus + tc.modify + "\n" + strings.ReplaceAll(cmd.Args[2], `require("ubus").connect(null, 1)`, "editBus")
				return run(cmd)
			}
			err := c.verifyWiFiEditRuntime(t.Context(), "cbw1234abcd")
			if (err == nil) != tc.want || err != nil && err != errUnavailable {
				t.Fatalf("ready=%v: %v", tc.want, err)
			}
		})
	}
}
