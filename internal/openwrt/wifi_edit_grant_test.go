package openwrt

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"testing"
)

func expandPowerWiFi(t *testing.T, c *Client) error {
	t.Helper()
	ap := powerWiFiAP(t, c)
	return c.UpdateWiFi(t.Context(), powerWiFiRef(t, c), WiFiUpdate{
		Password: powerWiFiPassword,
		Access: &WiFiUpdateAccess{Internet: true, LAN: true, Admin: true,
			ExpectedAccess: WiFiAccessSnapshot{Gateway: ap.Gateway, Internet: true}},
	})
}

// 复现原问题的纯放宽场景. 新密码生效以前, 已经持有旧密码的终端仍受原防火墙限制.
func TestWiFiEditExpandPowerLoss(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	for _, cut := range []string{"before-wireless", "wireless", "before-verify", "grant"} {
		t.Run(cut, func(t *testing.T) {
			c, old := newPowerWiFiEdit(t)
			cutWiFiProcess(t, c.wifiRoot, "expand", cut)
			checkPendingWiFi(t, c, "edit")
			next := old
			next.Admin, next.LAN = true, true
			key, want := powerWiFiPassword, next
			if cut == "before-wireless" {
				key, want = dualTestInput().Password, old
			}
			now := old
			if cut == "grant" {
				now = next
			}
			checkPowerWiFiEdit(t, c, key, now)
			boot := powerWiFiClient(t, c.wifiRoot, "")
			boot.RecoverWiFi(t.Context())
			checkPowerWiFiEdit(t, boot, key, want)
			checkPendingWiFi(t, boot, "")
		})
	}
}

func TestWiFiEditRetryWithoutRadioRestart(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	c, old := newPowerWiFiEdit(t)
	run := c.run
	reloads, checks := 0, 0
	ready := false
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/sbin/wifi" {
			reloads++
		}
		if cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == wifiEditRuntimeCode {
			checks++
			// 首次状态读取异常. 下一轮 netifd 仍在启动, 随后两个频段才都就绪.
			if checks == 1 {
				return json.NewEncoder(cmd.Stdout).Encode("incomplete")
			}
			return json.NewEncoder(cmd.Stdout).Encode(ready)
		}
		return run(cmd)
	}
	if err := expandPowerWiFi(t, c); !errors.Is(err, ErrWiFiEditPending) {
		t.Fatalf("expected pending recovery: %v", err)
	}
	if c.RetryWiFi(t.Context()) != WiFiRetry || reloads != 1 {
		t.Fatalf("reloaded while waiting: %d", reloads)
	}
	checkPowerWiFiEdit(t, c, powerWiFiPassword, old)
	checkPendingWiFi(t, c, "edit")
	ready = true
	if c.RetryWiFi(t.Context()) != WiFiRecovered || reloads != 1 {
		t.Fatalf("did not complete recovery: %d", reloads)
	}
	old.LAN, old.Admin = true, true
	checkPowerWiFiEdit(t, c, powerWiFiPassword, old)
	checkPendingWiFi(t, c, "")
}

func TestWiFiEditRetryAfterFirewallFailure(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	c, old := newPowerWiFiEdit(t)
	run := c.run
	block, reloads := true, 0
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/sbin/wifi" {
			reloads++
		}
		// 预检通过后, 有线 LAN 又被桥接到另一热点. 持续冲突时保留原权限.
		if block && cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == localWiFiCode {
			data, err := io.ReadAll(cmd.Stdin)
			var change zoneChange
			if err != nil || json.Unmarshal(data, &change) != nil {
				t.Fatal("invalid zone change")
			}
			if !change.Validate && change.After != nil && change.After.LAN {
				return json.NewEncoder(cmd.Stdout).Encode(zoneResult{State: "shared"})
			}
			cmd.Stdin = bytes.NewReader(data)
		}
		return run(cmd)
	}
	if err := expandPowerWiFi(t, c); !errors.Is(err, ErrWiFiEditPending) {
		t.Fatal(err)
	}
	for range 2 {
		if c.RetryWiFi(t.Context()) != WiFiRetry || reloads != 1 {
			t.Fatalf("reloaded radio during firewall retry: %d", reloads)
		}
		checkPowerWiFiEdit(t, c, powerWiFiPassword, old)
	}
	block = false
	if c.RetryWiFi(t.Context()) != WiFiRecovered || reloads != 1 {
		t.Fatal("firewall retry did not complete")
	}
	old.LAN, old.Admin = true, true
	checkPowerWiFiEdit(t, c, powerWiFiPassword, old)
	checkPendingWiFi(t, c, "")
}

func TestWiFiEditBandChangeWithAccess(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	c, old := newPowerWiFiEdit(t)
	change := WiFiUpdate{Radios: []string{"radio1"}, NewSSID: "Study", Password: powerWiFiPassword,
		Access: &WiFiUpdateAccess{ExpectedAccess: old, LAN: true}}
	if err := c.UpdateWiFi(t.Context(), powerWiFiRef(t, c), change); err != nil {
		t.Fatal(err)
	}
	var nets []WiFiNetwork
	read := func() WiFiNetwork {
		t.Helper()
		if err := c.runUCIScript(t.Context(), wifiCursor+`printf("%J",networks);`, nil, &nets); err != nil || len(nets) != 1 {
			t.Fatalf("read: %v", err)
		}
		return nets[0]
	}
	ap := read()
	if ap.SSID != "Study" || ap.Secondary != "" || ap.Radio != "radio1" || !ap.LAN || ap.Internet || ap.Admin {
		t.Fatal("unexpected single-band settings")
	}
	off := false
	change = WiFiUpdate{Radios: []string{"radio1", "radio0"}, Enabled: &off,
		Access: &WiFiUpdateAccess{ExpectedAccess: WiFiAccessSnapshot{Gateway: old.Gateway, LAN: true}, Internet: true}}
	if err := c.UpdateWiFi(t.Context(), testWiFiRef(ap), change); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.Secondary == "" || !got.Disabled || got.LAN || !got.Internet {
		t.Fatal("unexpected dual-band settings")
	}
	checkPendingWiFi(t, c, "")
}
