package openwrt

import (
	"os/exec"
	"testing"
)

// 过期请求应在首次核对热点时结束, 保留网段, 无线配置和恢复记录.
func rejectStaleWiFi(t *testing.T, c *Client, change func() error) {
	t.Helper()
	run, calls := c.run, 0
	c.run = func(cmd *exec.Cmd) error {
		calls++
		if calls != 1 || len(cmd.Args) != 3 || cmd.Args[2] != wifiWriteCode {
			t.Fatal("unexpected command after stale WiFi request")
		}
		return run(cmd)
	}
	defer func() { c.run = run }()
	if err := change(); err != ErrWiFiConflict || calls != 1 {
		t.Fatalf("expected conflict on first check, got %v, calls=%d", err, calls)
	}
	checkPendingWiFi(t, c, "")
}

func TestWiFiDeleteSnapshotUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	ctx := t.Context()
	c := powerWiFiClient(t, "", "")
	if err := c.AddWiFi(ctx, dualTestInput()); err != nil {
		t.Fatal(err)
	}
	dual := powerWiFiRef(t, c)
	single, replaced := dual, dual
	single.Secondary, replaced.Secondary = "", "radio2"
	if err := c.SetWiFiBands(ctx, dual, []string{"radio0"}); err != nil {
		t.Fatal(err)
	}
	rejectStaleWiFi(t, c, func() error { return c.DeleteWiFi(ctx, dual) })
	if err := c.SetWiFiBands(ctx, single, []string{"radio0", "radio1"}); err != nil {
		t.Fatal(err)
	}
	rejectStaleWiFi(t, c, func() error { return c.DeleteWiFi(ctx, single) })
	rejectStaleWiFi(t, c, func() error { return c.DeleteWiFi(ctx, replaced) })
	if powerWiFiRef(t, c) != dual {
		t.Fatal("original dual-band WiFi changed")
	}
	if err := c.DeleteWiFi(ctx, dual); err != nil {
		t.Fatal(err)
	}
	checkPendingWiFi(t, c, "")
}

func TestWiFiEditSnapshotUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	ctx := t.Context()
	c, access := newPowerWiFiEdit(t)
	dual := powerWiFiRef(t, c)
	single, replaced := dual, dual
	single.Secondary, replaced.Secondary = "", "radio2"
	off := false
	disable := WiFiUpdate{Enabled: &off}

	// 保留主接口和 SSID, 另一端先减少频段, 再扩回双频.
	if err := c.SetWiFiBands(ctx, dual, []string{"radio0"}); err != nil {
		t.Fatal(err)
	}
	rejectStaleWiFi(t, c, func() error { return c.UpdateWiFi(ctx, dual, disable) })
	if err := c.SetWiFiBands(ctx, single, []string{"radio0", "radio1"}); err != nil {
		t.Fatal(err)
	}
	rejectStaleWiFi(t, c, func() error { return c.UpdateWiFi(ctx, single, disable) })
	rejectStaleWiFi(t, c, func() error { return c.SetWiFiEnabled(ctx, replaced, false) })
	rejectStaleWiFi(t, c, func() error { return c.SetWiFiBands(ctx, single, []string{"radio1"}) })
	rejectStaleWiFi(t, c, func() error { return c.EditWiFi(ctx, single, "Study", powerWiFiPassword) })
	rejectStaleWiFi(t, c, func() error { return c.SetWiFiAccess(ctx, single, false, nil, nil, &access) })
	rejectStaleWiFi(t, c, func() error {
		return c.UpdateWiFi(ctx, single, WiFiUpdate{
			Password: powerWiFiPassword, Encryption: "sae", Enabled: &off, Radios: []string{"radio1"},
			Access: &WiFiUpdateAccess{ExpectedAccess: access, Admin: true},
		})
	})
	checkPowerWiFiEdit(t, c, dualTestInput().Password, access)

	// 重新读取后允许正常停用双频, 保留独立网段.
	if err := c.UpdateWiFi(ctx, powerWiFiRef(t, c), disable); err != nil {
		t.Fatal(err)
	}
	if ap := powerWiFiAP(t, c); !ap.Disabled || ap.Gateway != access.Gateway {
		t.Fatalf("unexpected state after confirmed disable: %+v", ap)
	}
	checkPendingWiFi(t, c, "")
}
