package openwrt

import (
	"os/exec"
	"testing"
)

func TestWiFiAddOpenUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	c := powerWiFiClient(t, "", "")
	ctx := t.Context()
	// 从正式配置回读每个开放接口, 同时核对原有的独立热点和新增热点的分组.
	const read = wifiCursor + `
for (let s in interfaces)
    if (s.encryption !== "none" || s.key != null || s.ieee80211w != null) exit(1);
printf("%J", networks);
`
	for _, secondary := range []string{"", "radio1"} {
		input := dualTestInput()
		input.Secondary, input.Encryption, input.Password = secondary, "none", ""
		if err := c.AddWiFi(ctx, input); err != nil {
			t.Fatal(err)
		}
		var rows []WiFiNetwork
		if err := c.runUCIScript(ctx, read, nil, &rows); err != nil || len(rows) != 2 ||
			rows[0].ID != "iot" || rows[0].CanChangeBands || rows[1].SSID != input.SSID ||
			rows[1].Radio != input.Radio || rows[1].Secondary != secondary || rows[1].Gateway == "" ||
			!rows[1].CanToggle || !rows[1].CanChangeBands || !rows[1].Internet || rows[1].LAN || rows[1].Admin {
			t.Fatalf("unexpected open networks: %+v, err=%v", rows, err)
		}
		ref := testWiFiRef(rows[1])
		if secondary == "" {
			if err := c.SetWiFiBands(ctx, ref, []string{"radio0", "radio1"}); err != nil {
				t.Fatal(err)
			}
			ref = powerWiFiRef(t, c)
			if err := c.EditWiFi(ctx, ref, ref.SSID, "new-example"); err != nil {
				t.Fatal(err)
			}
			if ap := powerWiFiAP(t, c); ap.Encryption != "psk2" || ap.Gateway != rows[1].Gateway {
				t.Fatalf("unexpected protected network: %+v", ap)
			}
		}
		if err := c.DeleteWiFi(ctx, ref); err != nil {
			t.Fatal(err)
		}
		checkPendingWiFi(t, c, "")
	}
}

func TestWiFiAddOpenUCIRejectSixGHz(t *testing.T) {
	const radio = "config wifi-device 'radio6'\n    option band '6g'\n"
	c := isolatedWireless(t, radio, func() error { t.Fatal("unexpected reload"); return nil })
	input := WiFiInput{Radio: "radio6", SSID: "Guest", Encryption: "none"}
	if err := c.AddWiFi(t.Context(), input); err != ErrInvalidWiFi {
		t.Fatalf("expected invalid authentication: %v", err)
	}
}
