package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccessFiles(t *testing.T) {
	for _, ports := range []string{"80 443", "80 443 8080", "80 443 9000"} {
		for path, content := range accessFiles(ports) {
			if !ValidAccessAsset(path, []byte(content)) || ValidAccessAsset(path, []byte(content+"extra")) {
				t.Fatalf("incorrect validation: %s", path)
			}
		}
	}
	for _, port := range []string{"00", "0", "65536", "80", "443", "8080 22", "8080\naccept", "08080"} {
		if ValidAccessAsset(accessInputPath, []byte(accessInput("80 443 "+port))) {
			t.Fatal(port)
		}
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, accessInputPath)
	if err := os.WriteFile(path, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	client := NewForListener(":8080")
	if err := client.ensureManagementAccess(t.Context(), root); !errors.Is(err, ErrManagementAccess) {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "custom" {
		t.Fatal("foreign file changed")
	}
	if _, err := os.Stat(filepath.Join(root, AccessTablePath)); !os.IsNotExist(err) {
		t.Fatal("partial files left")
	}
}

func TestAccessLifecycle(t *testing.T) {
	root := t.TempDir()
	client := NewForListener(":8080")
	active, registered, fail := false, false, false
	wifiPorts := "80 443 8080"
	reloads := 0
	client.run = func(cmd *exec.Cmd) error {
		switch cmd.Path {
		case "/usr/bin/ucode":
			if cmd.Args[2] != accessIncludeCode {
				t.Fatal("unexpected ucode script")
			}
			var req accessRequest
			if json.NewDecoder(cmd.Stdin).Decode(&req) != nil || req.Ports != client.managementPorts {
				t.Fatal("invalid registration")
			}
			if req.Undo != nil {
				if len(req.Undo.Added) > 0 {
					registered = false
				}
				if old, ok := req.Undo.Previous[testWiFiName]; ok {
					if wifiPorts != req.Ports || old.Target != "ACCEPT" {
						t.Fatal("lost previous WiFi policy")
					}
					wifiPorts = old.Ports
				}
			} else if !registered {
				registered = true
				io.WriteString(cmd.Stdout, `{"added":["a","b","c"]}`)
			} else if wifiPorts != req.Ports {
				fmt.Fprintf(cmd.Stdout, `{"added":[],"previous":{%q:{"ports":%q,"target":"ACCEPT"}}}`, testWiFiName, wifiPorts)
				wifiPorts = req.Ports
			} else {
				io.WriteString(cmd.Stdout, `{"added":[]}`)
			}
		case "/sbin/fw4":
			if cmd.Args[1] == "check" && fail {
				return errUnavailable
			}
			if cmd.Args[1] == "-q" {
				reloads++
				active = registered
			}
		case "/usr/sbin/nft":
			if !active {
				return errUnavailable
			}
			switch cmd.Args[len(cmd.Args)-1] {
			case "input":
				io.WriteString(cmd.Stdout, sshEntry+"\n"+accessInput(client.managementPorts)+"ct state established accept")
			case "capybara_access":
				io.WriteString(cmd.Stdout, `accept comment "cb-wired"
accept comment "cb-wifi-br-cbw12345678"`+"\n"+accessDeny)
			default:
				t.Fatal("unexpected nft command")
			}
		default:
			t.Fatal(cmd.Path)
		}
		return nil
	}
	run := func() error { return client.ensureManagementAccess(t.Context(), root) }
	fail = true
	if run() == nil || registered || reloads != 0 {
		t.Fatal("failed check retained registration")
	}
	for _, path := range AccessAssetPaths {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Fatal("failed check left files")
		}
	}
	fail = false
	if run() != nil || run() != nil || !registered || reloads != 1 {
		t.Fatal("registration not idempotent")
	}
	if client.checkManagement(t.Context(), "cbw12345678", true) != nil || client.checkManagement(t.Context(), "cbw12345678", false) == nil ||
		client.checkManagement(t.Context(), "cbw00000000", false) != nil {
		t.Fatal("stale permission accepted")
	}
	switchPort := func() error { return client.setManagementPort(t.Context(), 8899, root) }
	fail = true
	if switchPort() == nil || !registered || wifiPorts != "80 443 8080" || client.managementPorts != wifiPorts {
		t.Fatal("expected port rollback")
	}
	data, _ := os.ReadFile(filepath.Join(root, accessInputPath))
	if string(data) != accessInput("80 443 8080") {
		t.Fatal("lost old port")
	}
	fail = false
	if switchPort() != nil || reloads != 2 || wifiPorts != "80 443 8899" || client.managementPorts != wifiPorts {
		t.Fatal("failed to update port")
	}
	data, _ = os.ReadFile(filepath.Join(root, accessInputPath))
	if !strings.Contains(string(data), "8899") {
		t.Fatal("stale management port")
	}
	// 模拟旧版 -listen 已更新 nft 入口, 启动时仍需修复独立 WiFi 的旧端口.
	wifiPorts = "80 443 8080"
	client = &Client{run: client.run, managementPorts: "80 443 8899"}
	if run() != nil || run() != nil || reloads != 3 || wifiPorts != client.managementPorts {
		t.Fatal("startup migration failed")
	}
}

func TestSetManagementPortGuard(t *testing.T) {
	client := NewForListener(":8080")
	for _, port := range []int{-1, 0, 65536} {
		if err := client.SetManagementPort(t.Context(), port); err != ErrManagementAccess {
			t.Fatalf("accepted port %d", port)
		}
	}
	wifiWrites <- struct{}{}
	defer func() { <-wifiWrites }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := client.SetManagementPort(ctx, 8899); !errors.Is(err, context.Canceled) || client.managementPorts != "80 443 8080" {
		t.Fatal("concurrent WiFi change", err)
	}
}

func TestAccessEntry(t *testing.T) {
	entry := accessInput("80 443 8080")
	if !accessEntryMatches("iif lo accept\n"+entry+"ct state established accept", "80 443 8080") ||
		!accessEntryMatches(accessInput("80 123 443"), "80 443 123") {
		t.Fatal("expected active management ports")
	}
	for _, input := range []string{"", entry + entry, "ct state established accept\n" + entry, accessInput("80 443 8081"), accessInput("80 443"), "iifname eth1 " + entry} {
		if accessEntryMatches(input, "80 443 8080") {
			t.Fatalf("stale access rule: %s", input)
		}
	}
}
