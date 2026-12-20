package openwrt

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 重载和回滚后的重载都失败. 服务退出后, 持久记录仍要求核对实际运行状态.
func TestWiFiReloadRetry(t *testing.T) {
	c := testClient(t)
	testWiFiFiles(t, c)
	ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "private-ssid"}
	calls, probes, writes := 0, 0, 0
	status := "stale"
	run := func(cmd *exec.Cmd) error {
		if cmd.Path == "/sbin/wifi" {
			calls++
			if calls <= 3 {
				return errUnavailable
			}
			return nil
		}
		switch cmd.Args[2] {
		case wifiWriteCode:
			writes++
			record := checkPendingWiFi(t, c, "reload")
			data, _ := record.encode()
			if !slices.Equal(record.Reload.Radios, []string{"radio0"}) || strings.Contains(string(data), "private") {
				t.Fatal("expected only the affected wireless scope before commit")
			}
			return json.NewEncoder(cmd.Stdout).Encode(wifiResult{State: "ok", Before: "private-old", After: "private-new"})
		case wifiRollbackCode:
			writes++
			return nil
		case wifiReloadStatusCode:
			probes++
			return json.NewEncoder(cmd.Stdout).Encode(status)
		}
		t.Fatal("unexpected command")
		return nil
	}
	c.run = run
	ctx := t.Context()
	if err := c.SetWiFiEnabled(ctx, ref, false); err != ErrWiFiRollback || calls != 2 || c.WiFiRecoveryStatus() != WiFiRetry {
		t.Fatal(err, calls, c.WiFiRecoveryStatus())
	}
	checkPendingWiFi(t, c, "reload")
	boot := &Client{wifiRoot: c.wifiRoot, run: run}
	if boot.RecoverWiFi(ctx) != WiFiRetry || calls != 3 || probes != 1 {
		t.Fatal("lost failed reload after restart", calls, probes)
	}
	if boot.RetryWiFi(ctx) != WiFiRetry || calls != 4 || probes != 3 {
		t.Fatal("command success without runtime confirmation", calls, probes)
	}
	status = "waiting"
	if boot.RetryWiFi(ctx) != WiFiRetry || calls != 4 || probes != 4 {
		t.Fatal("restarted DFS", calls, probes)
	}
	// 恢复前管理员通过其它入口提交了新值. 重试只读当前配置.
	path := filepath.Join(c.wifiRoot, "etc/config/wireless")
	if err := os.WriteFile(path, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	status = "ready"
	for range 2 {
		if boot.RetryWiFi(ctx) != WiFiRecovered || probes != 5 || calls != 4 || writes != 2 {
			t.Fatal("unexpected retry", probes, calls, writes)
		}
		checkPendingWiFi(t, boot, "")
	}
	if current, err := os.ReadFile(path); err != nil || string(current) != "external" {
		t.Fatal("external change overwritten")
	}
}

func TestWiFiReloadScopeAndGuard(t *testing.T) {
	c := testClient(t)
	testWiFiFiles(t, c)
	ctx := t.Context()
	ref := WiFiRef{ID: "main", Radio: "radio1", Secondary: "radio0", SSID: "Home"}
	change := func() error { return c.SetWiFiBands(ctx, ref, []string{"radio2", "radio0"}) }
	status := "waiting"
	writes := 0
	c.run = func(cmd *exec.Cmd) error {
		switch cmd.Args[2] {
		case wifiWriteCode:
			writes++
			if writes == 1 {
				// UCI 可能已提交, 进程在返回结果前中断.
				return errUnavailable
			}
			return json.NewEncoder(cmd.Stdout).Encode(wifiResult{State: "same"})
		case wifiReloadStatusCode:
			return json.NewEncoder(cmd.Stdout).Encode(status)
		}
		t.Fatal("unexpected command")
		return nil
	}
	if err := change(); err != ErrWiFiRollback {
		t.Fatal(err)
	}
	record := checkPendingWiFi(t, c, "reload")
	if !slices.Equal(record.Reload.Radios, []string{"radio0", "radio1", "radio2"}) {
		t.Fatal(record.Reload.Radios)
	}
	if err := change(); err != ErrWiFiEditPending || writes != 1 {
		t.Fatal(err, writes)
	}
	for _, act := range []func() error{
		func() error { return c.SetWiFiEnabled(ctx, ref, false) },
		func() error { return c.SetWiFiAccess(ctx, ref, true, nil, nil, nil) },
		func() error { return c.DeleteWiFi(ctx, ref) },
	} {
		if err := act(); err != ErrWiFiEditPending || writes != 1 {
			t.Fatal("unverified group changed", err, writes)
		}
	}
	other := WiFiRef{ID: "guest", Radio: "radio1", SSID: "Guest"}
	if err := c.EditWiFi(ctx, other, other.SSID, "other-secret"); err != nil || writes != 2 {
		t.Fatal("independent AP blocked", err, writes)
	}
	checkPendingWiFi(t, c, "reload")
	status = "ready"
	if err := change(); err != ErrWiFiEditRecovered || writes != 2 || c.WiFiRecoveryStatus() != WiFiRecovered {
		t.Fatal("missing reconfirmation", err, writes)
	}
	if err := change(); err != nil || writes != 3 {
		t.Fatal(err, writes)
	}
	checkPendingWiFi(t, c, "")
}

// 修改网卡后重载失败. 一旦确认实际运行参数, 后台只重试清理恢复记录.
func TestWiFiReloadRadioCleanup(t *testing.T) {
	c := testClient(t)
	testWiFiFiles(t, c)
	snapshot := wifiSnapshot{
		WiFiConfig: WiFiConfig{Radios: []WiFiRadio{{ID: "radio0", Band: "2g"}}},
		Details: map[string]radioDetail{
			"radio0": {Channel: "auto", HTMode: "HE20", TXPower: "17", Powers: []int{10, 17}},
		},
		Before: "original",
	}
	input := WiFiRadioInput{ID: "radio0", Revision: snapshot.config().Radios[0].Settings.Revision, Channel: "auto", HTMode: "HE20", TXPower: "10"}
	reloads, probes := 0, 0
	dir := filepath.Join(c.wifiRoot, "etc/capybara/wifi-pending")
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/sbin/wifi" {
			reloads++
			return errUnavailable
		}
		switch cmd.Args[2] {
		case wifiRadioCheckCode:
			return json.NewEncoder(cmd.Stdout).Encode(snapshot)
		case wifiRadioWriteCode:
			checkPendingWiFi(t, c, "reload")
			return json.NewEncoder(cmd.Stdout).Encode(wifiResult{State: "ok", Before: "original", After: "updated"})
		case wifiRollbackCode:
			return nil
		case wifiReloadStatusCode:
			probes++
			var scope wifiReloadScope
			if json.NewDecoder(cmd.Stdin).Decode(&scope) != nil || scope.Section != "" || !slices.Equal(scope.Radios, []string{"radio0"}) {
				t.Fatal("unexpected radio scope")
			}
			if err := os.Chmod(dir, 0755); err != nil {
				t.Fatal(err)
			}
			return json.NewEncoder(cmd.Stdout).Encode("ready")
		}
		t.Fatal("unexpected command")
		return nil
	}
	ctx := t.Context()
	if err := c.SetWiFiRadio(ctx, input); err != ErrWiFiRollback || reloads != 2 {
		t.Fatal(err, reloads)
	}
	if c.RetryWiFi(ctx) != WiFiRetry || len(c.wifiCleanup) != 1 || probes != 1 {
		t.Fatal("missing cleanup retry")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if c.RetryWiFi(ctx) != WiFiRecovered || len(c.wifiCleanup) != 0 || probes != 1 || reloads != 2 {
		t.Fatal("replayed confirmed operation")
	}
	checkPendingWiFi(t, c, "")
}

func TestWiFiReloadAfterFirewall(t *testing.T) {
	network := wifiJournal{Action: "add", Name: testWiFiName, Zone: wifiZone{Gateway: "192.168.241.1"}}
	z := &testZones{fail: "firewall"}
	c := mockWiFiRecovery(t, z, map[wifiJournal]string{network: "retained"})
	for _, j := range []wifiJournal{network,
		*(wifiChange{Radio: &WiFiRadioInput{ID: "radio0"}}).reloadJournal(),
		*(wifiChange{Radio: &WiFiRadioInput{ID: "radio1"}}).reloadJournal(),
	} {
		if err := c.saveWiFiJournal(j); err != nil {
			t.Fatal(err)
		}
	}
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == wifiReloadStatusCode {
			var scope wifiReloadScope
			if err := json.NewDecoder(cmd.Stdin).Decode(&scope); err != nil {
				t.Fatal(err)
			}
			if scope.Radios[0] == "radio0" && !slices.Contains(z.events, "wifi") {
				return json.NewEncoder(cmd.Stdout).Encode("stale")
			}
			return json.NewEncoder(cmd.Stdout).Encode("ready")
		}
		return run(cmd)
	}
	if c.RecoverWiFi(t.Context()) != WiFiRetry || slices.Contains(z.events, "wifi") {
		t.Fatal("reloaded before firewall", z.events)
	}
	if pending, err := c.wifiJournals(); err != nil || len(pending) != 2 {
		t.Fatal("independent radio still pending", err, pending)
	}
	if c.RetryWiFi(t.Context()) != WiFiRecovered || !slices.Contains(z.events, "wifi") {
		t.Fatal("failed to verify after firewall reload", z.events)
	}
	checkPendingWiFi(t, c, "")
}
