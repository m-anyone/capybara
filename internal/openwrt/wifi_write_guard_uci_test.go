package openwrt

import (
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// 保留真实 UCI 和恢复记录, 只模拟无线接口暂时无法确认启动.
func waitingWiFiEdit(t *testing.T) (*Client, WiFiRef, WiFiAccessSnapshot, func()) {
	t.Helper()
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	c, old := newPowerWiFiEdit(t)
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == wifiEditRuntimeCode {
			return json.NewEncoder(cmd.Stdout).Encode("incomplete")
		}
		return run(cmd)
	}
	if err := expandPowerWiFi(t, c); !errors.Is(err, ErrWiFiEditPending) {
		t.Fatal(err)
	}
	checkPendingWiFi(t, c, "edit")
	return c, powerWiFiRef(t, c), old, func() { c.run = run }
}

func TestWiFiWriteGuardUCI(t *testing.T) {
	c, ref, old, ready := waitingWiFiEdit(t)
	ctx := t.Context()
	rename := func() error { return c.UpdateWiFi(ctx, ref, WiFiUpdate{NewSSID: "Study"}) }
	for name, change := range map[string]func() error{
		"rename":   rename,
		"password": func() error { return c.EditWiFi(ctx, ref, ref.SSID, "another-example") },
		"disable":  func() error { return c.SetWiFiEnabled(ctx, ref, false) },
		"bands":    func() error { return c.SetWiFiBands(ctx, ref, []string{"radio0"}) },
		"access":   func() error { return c.SetWiFiAccess(ctx, ref, false, nil, nil, &old) },
		"delete":   func() error { return c.DeleteWiFi(ctx, ref) },
	} {
		if err := change(); !errors.Is(err, ErrWiFiEditPending) {
			t.Fatalf("%s during recovery: %v", name, err)
		}
		checkPendingWiFi(t, c, "edit")
		checkPowerWiFiEdit(t, c, powerWiFiPassword, old)
	}

	// 首次改名只完成上次权限恢复, 重新确认后才写入新名称.
	ready()
	if err := rename(); !errors.Is(err, ErrWiFiEditRecovered) || !errors.Is(err, ErrWiFiConflict) {
		t.Fatalf("expected reconfirmation, got %v", err)
	}
	checkPendingWiFi(t, c, "")
	old.LAN, old.Admin = true, true
	checkPowerWiFiEdit(t, c, powerWiFiPassword, old)
	if err := rename(); err != nil {
		t.Fatal(err)
	}
	var networks []WiFiNetwork
	if err := c.runUCIScript(ctx, wifiCursor+`printf("%J",networks);`, nil, &networks); err != nil ||
		len(networks) != 1 || networks[0].SSID != "Study" || !networks[0].LAN || !networks[0].Admin {
		t.Fatalf("unexpected WiFi after reconfirmation: %+v, %v", networks, err)
	}
}

func TestWiFiWriteGuardSharedRadioUCI(t *testing.T) {
	c, _, old, ready := waitingWiFiEdit(t)
	ctx := t.Context()
	// 同一网卡上的其他热点可以改名. 修改网卡本身会影响双频热点的恢复摘要.
	addGuest := wifiCursor + `
let id = cfg.add("wireless", "wifi-iface", "guest");
if (!id || !cfg.set("wireless", id, "device", "radio0") ||
    !cfg.set("wireless", id, "mode", "ap") || !cfg.set("wireless", id, "ssid", "Guest") ||
    !cfg.commit("wireless")) exit(1);
printf("%J",id);`
	var id string
	if err := c.runUCIScript(ctx, addGuest, nil, &id); err != nil {
		t.Fatal(err)
	}
	guest := WiFiRef{ID: id, Radio: "radio0", SSID: "Guest"}
	if err := c.UpdateWiFi(ctx, guest, WiFiUpdate{NewSSID: "Other"}); err != nil {
		t.Fatalf("unrelated WiFi: %v", err)
	}
	save := func() error {
		return c.SetWiFiRadio(ctx, WiFiRadioInput{ID: "radio1", Revision: strings.Repeat("a", 32), Channel: "36"})
	}
	if err := save(); !errors.Is(err, ErrWiFiEditPending) {
		t.Fatalf("secondary radio: %v", err)
	}
	checkPendingWiFi(t, c, "edit")
	ready()
	if err := save(); !errors.Is(err, ErrWiFiEditRecovered) {
		t.Fatalf("expected radio reconfirmation: %v", err)
	}
	checkPendingWiFi(t, c, "")
	ap := powerWiFiAP(t, c)
	if !ap.LAN || !ap.Admin || ap.Gateway != old.Gateway {
		t.Fatalf("permissions after recovery: %+v", ap)
	}
}

// radio1 上两个停用的热点都在等待权限恢复. radio0 上的恢复任务应独立执行.
func TestWiFiWriteGuardMultipleUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	ctx := t.Context()
	c := powerWiFiClient(t, "", "")
	for _, ssid := range []string{"One", "Two", "Other"} {
		in := exampleWiFi()
		in.SSID = ssid
		if ssid != "Other" {
			in.Radio, in.Disabled = "radio1", true
		}
		if err := c.AddWiFi(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	var networks []WiFiNetwork
	if err := c.runUCIScript(ctx, wifiCursor+`printf("%J",networks);`, nil, &networks); err != nil {
		t.Fatal(err)
	}
	var checks []string
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == wifiEditRuntimeCode {
			var name string
			if err := json.NewDecoder(cmd.Stdin).Decode(&name); err != nil {
				t.Fatal(err)
			}
			checks = append(checks, name)
			return json.NewEncoder(cmd.Stdout).Encode("incomplete")
		}
		return run(cmd)
	}
	var shared []string
	admin := true
	for _, n := range networks {
		if n.Gateway == "" {
			continue
		}
		before := len(checks)
		if err := c.SetWiFiAccess(ctx, testWiFiRef(n), true, nil, &admin, nil); !errors.Is(err, ErrWiFiEditPending) {
			t.Fatalf("prepare %s: %v", n.SSID, err)
		}
		if len(checks) != before+1 {
			t.Fatalf("expected one runtime check for %s, got %v", n.SSID, checks[before:])
		}
		if n.Radio == "radio1" {
			shared = append(shared, checks[before])
		}
	}
	if len(shared) != 2 || len(checks) != 3 {
		t.Fatalf("unexpected setup: %v, %v", shared, checks)
	}
	// 直接调整信道和随新增热点开启射频都要检查相同的两个网段.
	slices.Sort(shared)
	radio := WiFiRadioInput{ID: "radio1", Revision: strings.Repeat("a", 32), Channel: "36"}
	add := exampleWiFi()
	add.Radio, add.SSID = "radio1", "New"
	for _, change := range []func() error{
		func() error { return c.SetWiFiRadio(ctx, radio) },
		func() error { return c.AddWiFi(ctx, add) },
	} {
		checks = nil
		err := change()
		slices.Sort(checks)
		if !errors.Is(err, ErrWiFiEditPending) || !slices.Equal(checks, shared) {
			t.Fatalf("unexpected recovery scope: %v, want %v, err=%v", checks, shared, err)
		}
		if remaining, err := c.wifiJournals(); err != nil || len(remaining) != 3 {
			t.Fatalf("expected all three edits to remain pending: count=%d, err=%v", len(remaining), err)
		}
	}
}
