package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// 使用临时 UCI 文件和固定命令替身, 同时校验整个核对及重载过程均持有两个写锁.
func mockWiFiRecovery(t *testing.T, z *testZones, outcomes map[wifiJournal]string) *Client {
	t.Helper()
	c := z.fake(t)
	zoneCommand := c.run
	c.run = func(cmd *exec.Cmd) error {
		if len(wifiWrites) != 1 || len(dhcpWrites) != 1 {
			t.Fatal("recovery command outside write locks")
		}
		switch {
		case slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", wifiReconcileCode}):
			var j wifiJournal
			if json.NewDecoder(cmd.Stdin).Decode(&j) != nil || outcomes[j] == "" {
				t.Fatal("unexpected recovery record")
			}
			state := outcomes[j]
			z.events = append(z.events, state)
			if state == "error" {
				return errors.New("private-uci-failure")
			}
			return json.NewEncoder(cmd.Stdout).Encode(map[string]string{"state": state})
		case slices.Equal(cmd.Args, []string{"/sbin/wifi", "reload"}):
			z.events = append(z.events, "wifi")
			if z.fail == "wifi" {
				z.fail = ""
				return errors.New("private-wifi-failure")
			}
			return nil
		default:
			return zoneCommand(cmd)
		}
	}
	return c
}

func TestRecoverWiFiIndependentJournals(t *testing.T) {
	zone := wifiZone{Gateway: "192.168.240.1", Internet: true}
	conflict := wifiJournal{Action: "add", Name: "cbw00000001", Zone: zone}
	retained := wifiJournal{Action: "add", Name: "cbw00000002", Zone: zone}
	removed := wifiJournal{Action: "delete", Name: "cbw00000003", Zone: zone}
	failed := wifiJournal{Action: "delete", Name: "cbw00000004", Zone: zone}
	z := new(testZones)
	outcomes := map[wifiJournal]string{conflict: "conflict", retained: "retained", removed: "removed", failed: "error"}
	c := mockWiFiRecovery(t, z, outcomes)
	for j := range outcomes {
		if err := c.saveWiFiJournal(j); err != nil {
			t.Fatal(err)
		}
	}
	bad := filepath.Join(c.wifiRoot, "etc/capybara/wifi-pending/cbw00000005.json")
	if err := os.WriteFile(bad, []byte("private-bad-record"), 0600); err != nil {
		t.Fatal(err)
	}

	// 两个可恢复的网段共用一次系统重载. 冲突、读取失败和损坏记录分别保留.
	ctx, logs := captureSteps(t, slog.LevelInfo)
	if c.RecoverWiFi(ctx) != WiFiRetry || c.WiFiRecoveryStatus() != WiFiRetry {
		t.Fatal("transient failure should take priority")
	}
	if got := strings.Join(z.events, " "); got != "conflict retained removed error check network firewall dnsmasq wifi" {
		t.Fatal(got)
	}
	checkSteps(t, ctx, logs, "WARN wifi.recover failed", "WARN wifi.recover failed", "WARN wifi.recover retry",
		"INFO wifi.reload success", "INFO wifi.retain success", "INFO wifi.cleanup success")
	if pending, err := c.wifiJournals(); err == nil || !slices.Equal(pending, []wifiJournal{conflict, failed}) {
		t.Fatalf("pending %+v: %v", pending, err)
	}
	if data, err := os.ReadFile(bad); err != nil || string(data) != "private-bad-record" {
		t.Fatalf("damaged journal changed: %v", err)
	}
	z.events = nil
	if c.RetryWiFi(ctx) != WiFiRetry {
		t.Fatal("temporary UCI failure")
	}
	if got := strings.Join(z.events, " "); got != "conflict error" {
		t.Fatal(got)
	}
	z.events = nil
	outcomes[failed] = "removed"
	if c.RetryWiFi(ctx) != WiFiBlocked || c.WiFiRecoveryStatus() != WiFiBlocked {
		t.Fatal("expected remaining conflicts")
	}
	if got := strings.Join(z.events, " "); got != "conflict removed check network firewall dnsmasq wifi" {
		t.Fatal(got)
	}
	if pending, err := c.wifiJournals(); err == nil || !slices.Equal(pending, []wifiJournal{conflict}) {
		t.Fatalf("recovery disturbed other records: %v %v", pending, err)
	}
	z.events = nil
	if c.RetryWiFi(ctx) != WiFiBlocked || !slices.Equal(z.events, []string{"conflict"}) {
		t.Fatal("reloaded a conflicted network", z.events)
	}
}

func TestRecoverWiFiRetry(t *testing.T) {
	for _, tc := range []struct{ fail, want string }{
		{"sync", "removed"},
		{"network", "removed check network"},
		{"firewall", "removed check network firewall"},
		{"dnsmasq", "removed check network firewall dnsmasq"},
		{"wifi", "removed check network firewall dnsmasq wifi"},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			j := wifiJournal{Action: "delete", Name: "cbw00000001", Zone: wifiZone{Gateway: "192.168.241.1"}}
			z := &testZones{fail: tc.fail}
			c := mockWiFiRecovery(t, z, map[wifiJournal]string{j: "removed"})
			if err := c.saveWiFiJournal(j); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(c.wifiRoot, "etc/config/firewall")
			if tc.fail == "sync" {
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
			}
			if c.RecoverWiFi(t.Context()) != WiFiRetry || c.WiFiRecoveryStatus() != WiFiRetry {
				t.Fatal("missing retry after start")
			}
			if got := strings.Join(z.events, " "); got != tc.want {
				t.Fatalf("failed attempt: %s", got)
			}
			if pending, err := c.wifiJournals(); err != nil || !slices.Equal(pending, []wifiJournal{j}) {
				t.Fatalf("lost retry record: %v %v", pending, err)
			}

			if tc.fail == "sync" {
				if err := os.Rename(path+".old", path); err != nil {
					t.Fatal(err)
				}
			}
			z.events = nil
			if c.RetryWiFi(t.Context()) != WiFiRecovered || c.WiFiRecoveryStatus() != WiFiRecovered {
				t.Fatal("missed recovery")
			}
			if got := strings.Join(z.events, " "); got != "removed check network firewall dnsmasq wifi" {
				t.Fatalf("retry: %s", got)
			}
			if pending, err := c.wifiJournals(); err != nil || len(pending) != 0 {
				t.Fatalf("cleanup: %v %v", pending, err)
			}
			z.events = nil
			if c.RetryWiFi(t.Context()) != WiFiRecovered {
				t.Fatal("retrying after recovery")
			}
			if len(z.events) != 0 {
				t.Fatalf("unexpected reload on next boot: %v", z.events)
			}
		})
	}
}

func TestRecoverWiFiBusy(t *testing.T) {
	for name, lock := range map[string]chan struct{}{"wifi": wifiWrites, "dhcp": dhcpWrites} {
		t.Run(name, func(t *testing.T) {
			j := wifiJournal{Action: "add", Name: "cbw00000001", Zone: wifiZone{Gateway: "192.168.242.1"}}
			z := new(testZones)
			c := mockWiFiRecovery(t, z, map[wifiJournal]string{j: "retained"})
			if err := c.saveWiFiJournal(j); err != nil {
				t.Fatal(err)
			}
			// 模拟系统启动期间已有 WiFi 或 DHCP 写入, 等待超时后交给后台恢复.
			func() {
				lock <- struct{}{}
				defer func() { <-lock }()
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
				defer cancel()
				if c.RecoverWiFi(ctx) != WiFiRetry || c.WiFiRecoveryStatus() != WiFiRetry {
					t.Fatal("no retry after startup timeout")
				}
				if ctx.Err() != context.DeadlineExceeded || len(z.events) != 0 {
					t.Fatalf("busy: %v %v", ctx.Err(), z.events)
				}
			}()
			if len(wifiWrites) != 0 || len(dhcpWrites) != 0 {
				t.Fatal("write lock retained")
			}
			if pending, err := c.wifiJournals(); err != nil || !slices.Equal(pending, []wifiJournal{j}) {
				t.Fatalf("pending: %v %v", pending, err)
			}
			if c.RetryWiFi(t.Context()) != WiFiRecovered {
				t.Fatal("missing recovery after other write completed")
			}
			checkPendingWiFi(t, c, "")
		})
	}
}
