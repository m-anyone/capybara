package openwrt

import (
	"encoding/json"
	"os/exec"
	"slices"
	"testing"
)

func TestWiFiAccessSnapshot(t *testing.T) {
	const gateway = "192.168.244.1"
	current := wifiZone{Gateway: gateway, Internet: true, LAN: true, Admin: false}
	ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "Home"}
	for _, tc := range []struct {
		name     string
		expected WiFiAccessSnapshot
	}{
		{"admin", WiFiAccessSnapshot{Gateway: gateway, Internet: true, LAN: true, Admin: true}},
		{"lan", WiFiAccessSnapshot{Gateway: gateway, Internet: true}},
		{"internet", WiFiAccessSnapshot{Gateway: gateway, LAN: true}},
		{"gateway", WiFiAccessSnapshot{Gateway: "192.168.243.1", Internet: true, LAN: true}},
		{"migrated", WiFiAccessSnapshot{Internet: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			z := testZones{name: testWiFiName, zone: &current}
			c := z.fake(t)
			run := c.run
			c.run = func(cmd *exec.Cmd) error {
				if slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", wifiWriteCode}) {
					var change wifiChange
					if json.NewDecoder(cmd.Stdin).Decode(&change) != nil || !change.Check || change.Toggle == nil {
						t.Fatal("stale edit reached wireless commit")
					}
					return json.NewEncoder(cmd.Stdout).Encode(wifiResult{State: "checked", Current: testWiFiName, Before: "b2xk", LAN: true})
				}
				return run(cmd)
			}
			err := c.SetWiFiAccess(t.Context(), ref, false, &tc.expected.LAN, &tc.expected.Admin, &tc.expected)
			if err != ErrWiFiConflict || !slices.Equal(z.events, []string{"probe"}) || len(z.changes) != 0 {
				t.Fatalf("err=%v operations=%v", err, z.events)
			}
		})
	}
	// 刷新弹窗后可以只修改公网, 此前撤销的管理页权限保持关闭.
	z := testZones{name: testWiFiName, zone: &current}
	expected := WiFiAccessSnapshot{Gateway: gateway, Internet: true, LAN: true}
	if _, err := z.fake(t).prepareWiFiNetwork(t.Context(), z.name, false, nil, nil, nil, &expected); err != nil || z.zone.Admin || z.zone.Internet || !z.zone.LAN {
		t.Fatalf("refresh: %v, %+v", err, z.zone)
	}
}
