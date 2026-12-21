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

func TestDeviceBlockUCIRecovery(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	ctx := t.Context()
	for _, action := range []string{"block", "unblock"} {
		for _, cut := range []string{"before-wireless", "wireless"} {
			t.Run(action+"/"+cut, func(t *testing.T) {
				c := powerWiFiClient(t, "", "")
				if action == "unblock" {
					blockRuntime(c, "")
					if _, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: blockMAC, Note: blockNote}, false, true); err != nil {
						t.Fatal(err)
					}
				}
				cutWiFiProcess(t, c.wifiRoot, action, cut)
				record := checkPendingWiFi(t, c, "reload")
				if record.Reload.BlockMAC != blockMAC {
					t.Fatal("missing affected MAC")
				}
				// 第一次恢复在重载时再次中断. 第二次启动以正式配置为准, 含管理员后来的修改.
				cutWiFiProcess(t, c.wifiRoot, "recover", "reload")
				checkPendingWiFi(t, c, "reload")
				boot := powerWiFiClient(t, c.wifiRoot, "")
				contents := blockConfig(t, boot) + "\nconfig other 'keep'\n option custom '1'\n"
				if err := os.WriteFile(filepath.Join(c.wifiRoot, "etc/config/wireless"), []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
				blockRuntime(boot, "")
				blocked := (action == "block") == (cut == "wireless")
				rows, err := boot.DeviceBlocks(ctx)
				if err != nil || slices.Contains(rows, DeviceBlock{MAC: blockMAC, Note: blockNote}) != blocked ||
					strings.Contains(contents, "list maclist '"+blockMAC+"'") != blocked {
					t.Fatal("unexpected persistent ACL", rows, err)
				}
				for range 2 {
					if boot.RecoverWiFi(ctx) != WiFiRecovered || blockConfig(t, boot) != contents {
						t.Fatal("replayed or lost external changes")
					}
					checkPendingWiFi(t, boot, "")
				}
			})
		}
	}
}

func TestDeviceBlockUCIRuntime(t *testing.T) {
	ctx := t.Context()
	c := isolatedWireless(t, strings.ReplaceAll(radioConfig, "option disabled '1'", ""), func() error { return nil })
	base := c.run
	blockRuntime(c, "")
	if _, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: blockMAC}, false, true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, modify, want string }{
		{"applied", "", "ready"},
		{"second band missing deny", `runtime.radio1.interfaces[0].config.macfilter=null;`, "stale"},
		{"guest old list", `runtime.radio0.interfaces[1].config.maclist=[];`, "stale"},
		{"client still associated", `clients["02:00:00:00:00:AB"]={assoc:true};`, "waiting"},
		{"disconnect only blocked device", `
clients["02:00:00:00:00:ab"]={assoc:true};
clients["02:00:00:00:00:cd"]={assoc:true};
let call = mock.call;
mock.call = function(obj, method, args) {
    if (method === "del_client") {
        if (obj !== "hostapd.phy-low" || args.addr !== target.blockMAC || !args.deauth || args.ban_time) exit(1);
        delete clients[args.addr];
    } else return call(obj, method, args);
};`, "ready"},
		{"client disconnected", `clients["02:00:00:00:00:ab"]={assoc:false};`, "ready"},
		{"unknown stations", "clients=null;", "waiting"},
		{"pending", "runtime.radio0.pending=true;", "waiting"},
		{"dfs", `aps["hostapd.phy-high"].dfs={cac_active:true};`, "waiting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c.run = base
			blockRuntime(c, tc.modify)
			var status string
			if err := c.runUCIScript(ctx, wifiReloadStatusCode, wifiReloadScope{BlockMAC: blockMAC}, &status); err != nil || status != tc.want {
				t.Fatal(status, err)
			}
		})
	}
}

func TestDeviceBlockIndependentRecovery(t *testing.T) {
	c := testClient(t)
	testWiFiFiles(t, c)
	ctx := t.Context()
	status := "waiting"
	reloads := 0
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/sbin/wifi" {
			reloads++
			return nil
		}
		encode := json.NewEncoder(cmd.Stdout).Encode
		switch cmd.Args[2] {
		case deviceBlockWriteCode:
			return encode(wifiResult{State: "ok", Before: "old", After: "new"})
		case wifiReloadStatusCode:
			var scope wifiReloadScope
			if json.NewDecoder(cmd.Stdin).Decode(&scope) != nil {
				t.Fatal("missing scope")
			}
			if scope.BlockMAC == blockOther {
				return encode("ready")
			}
			if reloads == 1 {
				return errUnavailable
			}
			return encode(status)
		case deviceBlockReadCode:
			return encode([]DeviceBlock{{MAC: blockMAC}, {MAC: blockOther}})
		}
		t.Fatal("unexpected command")
		return nil
	}
	if _, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: blockMAC}, false, true); err != ErrWiFiEditPending || c.WiFiRecoveryStatus() != WiFiRetry {
		t.Fatal("missing pending status", err)
	}
	if _, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: blockOther}, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: blockMAC}, true, false); err != ErrWiFiEditPending || reloads != 2 {
		t.Fatal("overwrote pending change", err)
	}
	checkPendingWiFi(t, c, "reload")
	status = "conflict"
	if c.RetryWiFi(ctx) != WiFiBlocked || reloads != 2 {
		t.Fatal("overwrote conflict")
	}
	status = "stale"
	if c.RetryWiFi(ctx) != WiFiRetry || reloads != 3 {
		t.Fatal("accepted stale filter")
	}
	status = "ready"
	if c.RetryWiFi(ctx) != WiFiRecovered || reloads != 3 {
		t.Fatal("missing recovery")
	}
	checkPendingWiFi(t, c, "")
}
