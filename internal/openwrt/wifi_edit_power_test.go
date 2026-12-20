package openwrt

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const powerWiFiPassword = "replaced-test-secret"

func editPowerWiFi(t *testing.T, c *Client) error {
	t.Helper()
	ap := powerWiFiAP(t, c)
	ref := testWiFiRef(ap)
	return c.UpdateWiFi(t.Context(), ref, WiFiUpdate{
		Password: powerWiFiPassword,
		Access: &WiFiUpdateAccess{
			ExpectedAccess: WiFiAccessSnapshot{Gateway: ap.Gateway, Internet: true},
			LAN:            true, Admin: true,
		},
	})
}

func newPowerWiFiEdit(t *testing.T) (*Client, WiFiAccessSnapshot) {
	t.Helper()
	c := powerWiFiClient(t, "", "")
	// 本场景有线 LAN 独立, 双频热点可以申请 LAN 互访.
	radios, _, _ := strings.Cut(testRadios, "config wifi-iface")
	if err := os.WriteFile(filepath.Join(c.wifiRoot, "etc/config/wireless"), []byte(radios), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.AddWiFi(t.Context(), dualTestInput()); err != nil {
		t.Fatal(err)
	}
	before := WiFiAccessSnapshot{Gateway: powerWiFiAP(t, c).Gateway, Internet: true}
	checkPowerWiFiEdit(t, c, dualTestInput().Password, before)
	return c, before
}

// 两个频段在临时 UCI 内核对密钥, 只返回核对结果.
func checkPowerWiFiEdit(t *testing.T, c *Client, key string, want WiFiAccessSnapshot) {
	t.Helper()
	ap := powerWiFiAP(t, c)
	if ap.Disabled || ap.Gateway != want.Gateway || ap.Internet != want.Internet || ap.LAN != want.LAN || ap.Admin != want.Admin {
		t.Fatalf("permission mismatch: got %+v, want %+v", ap, want)
	}
	const verify = wifiCursor + `
let key = json(fs.stdin.read("all")), members = groups[networks[0].id];
printf("%J", length(networks) === 1 && length(members) === 2 &&
    members[0].key === key && members[1].key === key);
`
	var ok bool
	if err := c.runUCIScript(t.Context(), verify, key, &ok); err != nil || !ok {
		t.Fatalf("unexpected dual-band credentials: %v", err)
	}
}

func TestWiFiEditPowerLoss(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	for _, at := range []string{"firewall", "before-wireless", "wireless", "before-verify", "grant"} {
		t.Run(at, func(t *testing.T) {
			c, before := newPowerWiFiEdit(t)
			cutWiFiProcess(t, c.wifiRoot, "edit", at)
			checkPendingWiFi(t, c, "edit")

			// 无线已落盘时恢复目标, 其余情况恢复原配置. 放行前只保留两端都允许的访问.
			key, want := dualTestInput().Password, before
			if at != "firewall" && at != "before-wireless" {
				key, want = powerWiFiPassword, WiFiAccessSnapshot{Gateway: before.Gateway, LAN: true, Admin: true}
			}
			current := WiFiAccessSnapshot{Gateway: before.Gateway}
			if at == "grant" {
				current = want
			}
			checkPowerWiFiEdit(t, c, key, current)
			if at == "before-wireless" || at == "wireless" {
				// 分别在回退到旧策略和继续应用新策略时再次中断.
				cutWiFiProcess(t, c.wifiRoot, "recover", "firewall")
				checkPendingWiFi(t, c, "edit")
			}
			for range 2 {
				boot := powerWiFiClient(t, c.wifiRoot, "")
				boot.RecoverWiFi(t.Context())
				checkPendingWiFi(t, boot, "")
				checkPowerWiFiEdit(t, boot, key, want)
			}
		})
	}

	t.Run("retry-reload", func(t *testing.T) {
		// 放行提交后中断. 启动时先收紧, 无线重载失败时保持严格权限并等待下次恢复.
		c, before := newPowerWiFiEdit(t)
		cutWiFiProcess(t, c.wifiRoot, "edit", "grant")
		boot := powerWiFiClient(t, c.wifiRoot, "")
		run := boot.run
		attempted := false
		restricted := WiFiAccessSnapshot{Gateway: before.Gateway}
		boot.run = func(cmd *exec.Cmd) error {
			if cmd.Path == "/sbin/wifi" {
				attempted = true
				checkPowerWiFiEdit(t, boot, powerWiFiPassword, restricted)
				return errUnavailable
			}
			return run(cmd)
		}
		if boot.RecoverWiFi(t.Context()) != WiFiRetry || !attempted {
			t.Fatal("expected wireless reload")
		}
		checkPendingWiFi(t, boot, "edit")
		checkPowerWiFiEdit(t, boot, powerWiFiPassword, restricted)
		boot.run = run
		if boot.RetryWiFi(t.Context()) != WiFiRecovered {
			t.Fatal("expected background recovery")
		}
		checkPendingWiFi(t, boot, "")
		checkPowerWiFiEdit(t, boot, powerWiFiPassword, WiFiAccessSnapshot{Gateway: before.Gateway, LAN: true, Admin: true})
	})

	for _, pkg := range []string{"wireless", "firewall"} {
		t.Run("external-"+pkg, func(t *testing.T) {
			c, before := newPowerWiFiEdit(t)
			cutWiFiProcess(t, c.wifiRoot, "edit", "wireless")
			checkPendingWiFi(t, c, "edit")
			// 模拟管理员通过 LuCI 或 SSH 修改双频密码, 或单独打开管理页.
			key, want := powerWiFiPassword, WiFiAccessSnapshot{Gateway: before.Gateway}
			if pkg == "wireless" {
				key = "external-test-secret"
			} else {
				want.Admin = true
			}
			const modify = wifiCursor + `
let change = json(fs.stdin.read("all")), members = groups[networks[0].id];
if (change.pkg === "wireless") {
    for (let s in members)
        if (!cfg.set("wireless", s[".name"], "key", change.key)) exit(1);
} else if (!cfg.set("firewall", network(members[0]) + "_admin", "target", "ACCEPT")) exit(1);
if (!cfg.commit(change.pkg)) exit(1);
`
			if err := c.runUCIScript(t.Context(), modify, map[string]string{"pkg": pkg, "key": key}, nil); err != nil {
				t.Fatal(err)
			}
			checkPowerWiFiEdit(t, c, key, want)
			boot := powerWiFiClient(t, c.wifiRoot, "")
			boot.RecoverWiFi(t.Context())
			checkPendingWiFi(t, boot, "")
			checkPowerWiFiEdit(t, boot, key, want)
		})
	}
}
