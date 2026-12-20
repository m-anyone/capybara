package openwrt

import (
	"os/exec"
	"testing"
)

func limitPowerWiFi(t *testing.T, c *Client) error {
	t.Helper()
	ap := powerWiFiAP(t, c)
	return c.UpdateWiFi(t.Context(), testWiFiRef(ap), WiFiUpdate{
		Password: powerWiFiPassword,
		Access: &WiFiUpdateAccess{Internet: true, Limit: &WiFiLimit{Upload: 128},
			ExpectedAccess: WiFiAccessSnapshot{Gateway: ap.Gateway, Internet: true}},
	})
}

func TestWiFiLimitPowerLoss(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	for _, at := range []string{"firewall", "wireless"} {
		t.Run(at, func(t *testing.T) {
			c := powerWiFiClient(t, "", "")
			input := dualTestInput()
			input.Limit = WiFiLimit{Download: 512}
			if err := c.AddWiFi(t.Context(), input); err != nil {
				t.Fatal(err)
			}
			// 同时更换密码和两向限速, 重载核验完成前采用逐方向更严格的策略.
			cutWiFiProcess(t, c.wifiRoot, "limit", at)
			checkPendingWiFi(t, c, "edit")
			limitWiFiRef(t, c, WiFiLimit{Upload: 128, Download: 512})
			want := input.Limit
			if at == "wireless" {
				want = WiFiLimit{Upload: 128}
				cutWiFiProcess(t, c.wifiRoot, "recover", "firewall")
				checkPendingWiFi(t, c, "edit")
			}
			for range 2 {
				boot := powerWiFiClient(t, c.wifiRoot, "")
				if boot.RecoverWiFi(t.Context()) != WiFiRecovered {
					t.Fatal("expected recovery after restart")
				}
				limitWiFiRef(t, boot, want)
				checkPendingWiFi(t, boot, "")
			}
		})
	}
}
