package openwrt

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 从隔离的正式 UCI 读取页面上的原值和版本, 避免查询真实运行设备.
func limitWiFiRef(t *testing.T, c *Client, want WiFiLimit) WiFiRef {
	t.Helper()
	const read = wifiCursor + wifiRevisionCode + `
let entry = networks[length(networks) - 1];
entry.revision = apRevision(entry);
printf("%J", entry);
`
	var ap WiFiNetwork
	if err := c.runWiFiScript(t.Context(), read, nil, &ap); err != nil || !ValidRevision(ap.Revision) ||
		ap.Limit != want || ap.Gateway == "" || !ap.CanToggle {
		t.Fatalf("unexpected WiFi limit: %+v, err=%v", ap, err)
	}
	ref := testWiFiRef(ap)
	ref.Revision = ap.Revision
	return ref
}

func TestWiFiLimitUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	ctx := t.Context()
	c := powerWiFiClient(t, "", "")
	input := dualTestInput()
	input.Encryption, input.Password = "none", ""
	input.Limit = WiFiLimit{Upload: 100, Download: 10_000_000}
	if err := c.AddWiFi(ctx, input); err != nil {
		t.Fatal(err)
	}
	before := limitWiFiRef(t, c, input.Limit)
	ap := powerWiFiAP(t, c)
	snapshot := WiFiAccessSnapshot{Gateway: ap.Gateway, Internet: true}
	edit := func(ref WiFiRef, limit WiFiLimit) error {
		return c.UpdateWiFi(ctx, ref, WiFiUpdate{Access: &WiFiUpdateAccess{
			Internet: true, Limit: &limit, ExpectedAccess: snapshot,
		}})
	}
	checkCount := func(want int) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(c.wifiRoot, "etc/config/firewall"))
		if err != nil || strings.Count(string(data), "config capybara_wifi_limit ") != want {
			t.Fatalf("expected %d aggregate limit sections: %v", want, err)
		}
	}
	checkCount(1)
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/sbin/wifi" || cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == wifiEditRuntimeCode {
			t.Fatal("unexpected radio operation during a limit-only change")
		}
		return run(cmd)
	}
	// 两端同时调整同一个双频热点. 旧版本被拒绝, 重新核对后可以取消和重新开启.
	next := WiFiLimit{Upload: 128}
	if err := edit(before, next); err != nil {
		t.Fatal(err)
	}
	rejectStaleWiFi(t, c, func() error { return edit(before, WiFiLimit{}) })
	if err := edit(limitWiFiRef(t, c, next), WiFiLimit{}); err != nil {
		t.Fatal(err)
	}
	checkCount(0)
	if err := edit(limitWiFiRef(t, c, WiFiLimit{}), input.Limit); err != nil {
		t.Fatal(err)
	}
	checkCount(1)
	c.run = run
	// 旧客户端单独修改权限时沿用上限, 删除热点时同时回收限速段.
	if err := c.SetWiFiAccess(ctx, limitWiFiRef(t, c, input.Limit), false, nil, nil, &snapshot); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteWiFi(ctx, limitWiFiRef(t, c, input.Limit)); err != nil {
		t.Fatal(err)
	}
	checkCount(0)
	checkPendingWiFi(t, c, "")
}

func TestWiFiLimitUCIShared(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	c := powerWiFiClient(t, "", "")
	ctx := t.Context()
	ref := WiFiRef{ID: "iot", Radio: "radio0", SSID: "IoT"}
	limit := WiFiLimit{Download: 512}
	access := WiFiUpdateAccess{Limit: &limit, Internet: true, ExpectedAccess: WiFiAccessSnapshot{Internet: true}}
	if err := c.UpdateWiFi(ctx, ref, WiFiUpdate{Access: &access}); err != nil {
		t.Fatal(err)
	}
	ref = limitWiFiRef(t, c, limit)
	// LuCI 暂存与管理员自定义字段都应保留, 删除请求在无线提交前结束.
	delta := filepath.Join(c.wifiRoot, "delta/firewall")
	if err := os.WriteFile(delta, []byte("firewall.lan.input='REJECT'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rejectStaleWiFi(t, c, func() error { return c.DeleteWiFi(ctx, ref) })
	if err := os.Rename(delta, delta+".bak"); err != nil {
		t.Fatal(err)
	}
	const modify = wifiCursor + `
let id = network(groups.iot[0]) + "_limit";
if (!cfg.set("firewall", id, "custom", "keep") || !cfg.commit("firewall")) exit(1);
`
	if err := c.runUCIScript(ctx, modify, nil, nil); err != nil {
		t.Fatal(err)
	}
	ref = limitWiFiRef(t, c, WiFiLimit{})
	rejectStaleWiFi(t, c, func() error { return c.DeleteWiFi(ctx, ref) })
}
