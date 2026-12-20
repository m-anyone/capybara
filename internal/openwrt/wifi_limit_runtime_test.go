package openwrt

import (
	"fmt"
	"strings"
	"testing"
)

func testWiFiLimitRules(name string, zone *wifiZone) string {
	result := "table inet capybara_wire {\n chain cb_access_v1 { }\n"
	if zone != nil && zone.Limit.Upload > 0 {
		result += fmt.Sprintf(` chain wifi_upload {
  type filter hook prerouting priority raw - 10; policy accept;
  iifname "br-%s" limit rate over %d bytes/second burst 64 kbytes counter packets 10 bytes 1000 drop comment "cb-limit-upload-%s-%d"
 }
`, name, zone.Limit.Upload*125, name, zone.Limit.Upload)
	}
	if zone != nil && zone.Limit.Download > 0 {
		result += fmt.Sprintf(` chain wifi_download {
  type filter hook postrouting priority srcnat + 10; policy accept;
  oifname "br-%s" limit rate over %d bytes/second burst 64 kbytes counter packets 0 bytes 0 drop comment "cb-limit-download-%s-%d"
 }
`, name, zone.Limit.Download*125, name, zone.Limit.Download)
	}
	return result + "}\n"
}

func TestWiFiLimitRuntime(t *testing.T) {
	const name = "cbw12345678"
	zone := wifiZone{Limit: WiFiLimit{Download: 1024, Upload: 1250}}
	table := testWiFiLimitRules(name, &zone)
	compressed := strings.Replace(table, "128000 bytes", "125 kbytes", 1)
	if !wifiLimitActive(table, name, zone.Limit) || !wifiLimitActive(compressed, name, zone.Limit) ||
		!wifiLimitActive(table, "cbw00000000", WiFiLimit{}) || wifiLimitActive(table, name, WiFiLimit{}) {
		t.Fatal("failed to verify aggregate limits")
	}
	if wifiLimitActive(strings.ReplaceAll(table, "cb-limit-", "old-"), name, WiFiLimit{}) {
		t.Fatal("accepted stale rules with changed comments")
	}
	for _, change := range [][2]string{
		{"prerouting", "postrouting"}, {"oifname", "iifname"}, {"br-" + name, "br-lan"},
		{"drop comment", "accept comment"}, {"128000", "128001"}, {"-1250", "-1251"},
	} {
		if wifiLimitActive(strings.Replace(table, change[0], change[1], 1), name, zone.Limit) {
			t.Fatalf("accepted stale rule: %q", change)
		}
	}
}

func TestWiFiLimitRuntimeRetry(t *testing.T) {
	j := wifiJournal{Action: "add", Name: testWiFiName, Zone: wifiZone{
		Gateway: "192.168.241.1", Limit: WiFiLimit{Upload: 1000},
	}}
	// 模拟启动时防火墙仅恢复了管理入口. 保留进度, 稍后按实际限速规则重新核对.
	z := &testZones{name: j.Name}
	c := mockWiFiRecovery(t, z, map[wifiJournal]string{j: "retained"})
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	if c.RecoverWiFi(t.Context()) != WiFiRetry {
		t.Fatal("accepted missing rate limit")
	}
	checkPendingWiFi(t, c, "add")
	z.zone = &j.Zone
	if c.RetryWiFi(t.Context()) != WiFiRecovered {
		t.Fatal("failed to confirm restored rate limit")
	}
	checkPendingWiFi(t, c, "")
}
