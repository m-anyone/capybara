package openwrt

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWiFiRetryAddAndDelete(t *testing.T) {
	for _, action := range []string{"add", "delete"} {
		t.Run(action, func(t *testing.T) {
			j := wifiJournal{Action: action, Name: "cbw1234abcd", Zone: wifiZone{Gateway: "192.168.241.1"}}
			z := new(testZones)
			outcomes := map[wifiJournal]string{j: "retained"}
			c := mockWiFiRecovery(t, z, outcomes)
			if err := c.saveWiFiJournal(j); err != nil {
				t.Fatal(err)
			}
			for attempt := range 3 {
				z.fail = "wifi"
				check := c.RetryWiFi
				if attempt == 0 {
					check = c.RecoverWiFi
				}
				if check(t.Context()) != WiFiRetry || c.WiFiRecoveryStatus() != WiFiRetry {
					t.Fatal("stopped retrying too early")
				}
				checkPendingWiFi(t, c, action)
			}
			// 管理员在两次重试之间改动网络, 下一次先重新核对并保留冲突.
			z.events = nil
			outcomes[j] = "conflict"
			if c.RetryWiFi(t.Context()) != WiFiBlocked || !slices.Equal(z.events, []string{"conflict"}) {
				t.Fatal("overrode external edit", z.events)
			}
			checkPendingWiFi(t, c, action)
			outcomes[j] = "retained"
			if c.RetryWiFi(t.Context()) != WiFiRecovered || c.WiFiRecoveryStatus() != WiFiRecovered {
				t.Fatal("manual recheck did not complete")
			}
			checkPendingWiFi(t, c, "")
		})
	}
}

func TestWiFiRetryCleanupOnly(t *testing.T) {
	for _, fixture := range []func(*testing.T) (*Client, wifiJournal, string){journalFixture, editJournalFixture} {
		c, j, path := fixture(t)
		if err := c.saveWiFiJournal(j); err != nil {
			t.Fatal(err)
		}
		// 已经完成 UCI 和运行状态核对, 只在最后清理时暂时无法访问私有目录.
		if err := os.Chmod(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		c.run = func(*exec.Cmd) error { t.Fatal("reloaded during cleanup"); return nil }
		if c.finishWiFiJournal(t.Context(), &j) != WiFiRetry || c.WiFiRecoveryStatus() != WiFiRetry {
			t.Fatal("cleanup retry not registered")
		}
		if c.RetryWiFi(t.Context()) != WiFiRetry {
			t.Fatal("dropped inaccessible journal")
		}
		if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		// 暂存期间同名记录被替换. 清理只接受原内容.
		next := j
		next.Zone.Admin = !j.Zone.Admin
		data, err := next.encode()
		if err != nil || os.WriteFile(path, data, 0600) != nil {
			t.Fatal("failed to replace journal")
		}
		if c.RetryWiFi(t.Context()) != WiFiBlocked {
			t.Fatal("expected replaced journal conflict")
		}
		if got := checkPendingWiFi(t, c, j.Action); got.Zone != next.Zone {
			t.Fatal("replacement journal changed")
		}
		data, err = j.encode()
		if err != nil || os.WriteFile(path, data, 0600) != nil {
			t.Fatal("failed to restore original journal")
		}
		if c.RetryWiFi(t.Context()) != WiFiRecovered || len(c.wifiCleanup) != 0 {
			t.Fatal("failed to finish cleanup")
		}
		checkPendingWiFi(t, c, "")
	}
}

func TestWiFiRetryFirewallBeforeRadio(t *testing.T) {
	j := wifiJournal{Action: "add", Name: "cbw1234abcd", Zone: wifiZone{Gateway: "192.168.241.1", Ports: managementPorts(8080)}}
	z := &testZones{name: j.Name, zone: &j.Zone}
	c := mockWiFiRecovery(t, z, map[wifiJournal]string{j: "retained"})
	c.accessReady, c.managementPorts = true, j.Zone.Ports
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	stale, run := true, c.run
	c.run = func(cmd *exec.Cmd) error {
		switch strings.Join(cmd.Args, " ") {
		case "/usr/sbin/nft -n list chain inet fw4 input":
			_, err := io.WriteString(cmd.Stdout, sshEntry+"\n"+accessInput(c.managementPorts))
			return err
		case "/usr/sbin/nft -n list chain inet fw4 capybara_access":
			rules := `accept comment "cb-wired"` + "\n" + accessDeny
			if stale {
				rules += `accept comment "cb-wifi-br-cbw1234abcd"`
			}
			_, err := io.WriteString(cmd.Stdout, rules)
			return err
		}
		return run(cmd)
	}
	if c.RetryWiFi(t.Context()) != WiFiRetry || slices.Contains(z.events, "wifi") {
		t.Fatal("stale management policy", z.events)
	}
	stale, z.fail = false, "block"
	if c.RetryWiFi(t.Context()) != WiFiRetry || slices.Contains(z.events, "wifi") {
		t.Fatal("missing isolation rule", z.events)
	}
	checkPendingWiFi(t, c, "add")
	if c.RetryWiFi(t.Context()) != WiFiRecovered || !slices.Contains(z.events, "wifi") {
		t.Fatal("failed to recover after firewall", z.events)
	}
	checkPendingWiFi(t, c, "")
}

func TestWiFiRetryBeforeRelatedWrite(t *testing.T) {
	j := wifiJournal{Action: "delete", Name: "cbw1234abcd", Zone: wifiZone{Gateway: "192.168.241.1"}}
	z := &testZones{fail: "network"}
	c := mockWiFiRecovery(t, z, map[wifiJournal]string{j: "retained"})
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == wifiWriteCode {
			return json.NewEncoder(cmd.Stdout).Encode(map[string][]string{"recover": {j.Name}})
		}
		return run(cmd)
	}
	ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "Home"}
	if err := c.SetWiFiEnabled(t.Context(), ref, false); !errors.Is(err, ErrWiFiEditPending) || c.WiFiRecoveryStatus() != WiFiRetry {
		t.Fatal("failed to defer related edit", err)
	}
	if err := c.SetWiFiEnabled(t.Context(), ref, false); !errors.Is(err, ErrWiFiEditRecovered) || c.WiFiRecoveryStatus() != WiFiRecovered {
		t.Fatal("missing reconfirmation after recovery", err)
	}
	checkPendingWiFi(t, c, "")
}
