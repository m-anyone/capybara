package openwrt

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestWiFiHealthUCI(t *testing.T) {
	wireless := strings.NewReplacer("option disabled '1'", "", "'lan'", "'cbw1234abcd'", "Home", "青青草原").Replace(radioConfig)
	c := isolatedWireless(t, wireless, func() error { t.Fatal("unexpected wireless reload"); return nil })
	run := c.run
	// 实际 UCI, 由同一热点版本读取两个频段, 系统调用只使用测试数据.
	const bus = `
let testBus = {
    call: function(obj, method, args) {
        if (obj === "network.wireless") return {
            radio0:{up:true, interfaces:[{section:"low",ifname:"ap0",config:{mode:"ap",ssid:"青青草原"}}]},
            radio1:{up:true, interfaces:[{section:"high",ifname:"ap1",config:{mode:"ap",ssid:"青青草原"}}]}
        };
        if (method === "get_status") return {status:"ENABLED",ssid:"青青草原",key:"private-info"};
        if (method === "get_clients") return {clients:{
            "02:00:00:00:00:AA":{assoc:true}, "02:00:00:00:00:BB":{assoc:true}
        }};
        if (method === "getDHCPLeases") return {dhcp_leases:[
            {macaddr:"02:00:00:00:00:aa",ipaddr:"192.168.240.123",expires:600},
            {macaddr:"02:00:00:00:00:bb",ipaddr:"192.168.241.100",expires:600},
            {macaddr:"02:00:00:00:00:bb",ipaddr:"192.168.240.100",expires:0},
            {macaddr:"02:00:00:00:00:cc",ipaddr:"192.168.240.101",expires:600}
        ]};
        if (obj === "network.interface.cbw1234abcd") return {
            up:true, l3_device:"br-cbw1234abcd", "ipv4-address":[{address:"192.168.240.1",mask:24}]
        };
        if (obj === "network.device" && args.name === "br-cbw1234abcd")
            return {"bridge-members":["ap0","ap1"]};
        return null;
    }
};
`
	fixture := bus
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" {
			cmd.Args[2] = fixture + strings.ReplaceAll(cmd.Args[2], `require("ubus").connect(null, 1)`, "testBus")
		}
		return run(cmd)
	}
	cfg, err := c.WiFi(t.Context())
	if err != nil || len(cfg.Networks) != 2 {
		t.Fatal(cfg, err)
	}
	target := WiFiHealthTarget{cfg.Networks[0].ID, cfg.Networks[0].Revision}
	for _, attached := range []bool{true, false} {
		if !attached {
			fixture = strings.Replace(bus, `"ap0","ap1"`, `"ap0","other"`, 1)
		}
		var s wifiHealthSample
		if err := c.runWiFiScript(t.Context(), wifiHealthCode, target, &s); err != nil || s.Conflict ||
			s.Name != "cbw1234abcd" || s.AP.Secondary != "radio1" || s.Link == nil || s.Link.Attached == nil ||
			*s.Link.Attached != attached || s.Runtime["radio1"].Status != "ENABLED" ||
			s.AP.Connected == nil || *s.AP.Connected != 2 || s.Leases == nil || *s.Leases != 1 {
			t.Fatalf("sample: %+v, link: %+v, err: %v", s, s.Link, err)
		}
		check, gateway := s.checkBridge()
		if attached && (check.Status != "pass" || gateway != "192.168.240.1") || !attached && (check.Status != "fail" || gateway != "") {
			t.Fatal(check, gateway)
		}
	}
	for _, current := range []bool{true, false} {
		if !current {
			target.Revision = strings.Repeat("0", 32)
		}
		var same bool
		if err := c.runWiFiScript(t.Context(), wifiHealthConfirmCode, target, &same); err != nil || current != same {
			t.Fatal(err, same)
		}
		var data json.RawMessage
		if err := c.runWiFiScript(t.Context(), wifiHealthCode, target, &data); err != nil || strings.Contains(string(data), "private-info") ||
			strings.Contains(string(data), "02:00:00:") || strings.Contains(string(data), "test-secret") || strings.Contains(string(data), "conflict") == current {
			t.Fatal(err, string(data))
		}
	}
}
