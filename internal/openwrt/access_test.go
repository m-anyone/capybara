package openwrt

import (
	"errors"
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
	reloads := 0
	client.run = func(cmd *exec.Cmd) error {
		switch cmd.Path {
		case "/usr/bin/ucode":
			if cmd.Args[2] != accessIncludeCode {
				t.Fatal("unexpected ucode script")
			}
			body, _ := io.ReadAll(cmd.Stdin)
			if string(body) != "false" {
				registered = false
			} else if !registered {
				registered = true
				io.WriteString(cmd.Stdout, `{"added":["a","b","c"]}`)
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
				io.WriteString(cmd.Stdout, accessInput(client.managementPorts)+"ct state established accept")
			case "capybara_access":
				io.WriteString(cmd.Stdout, `accept comment "cb-wired"
accept comment "cb-wifi-br-cbw12345678"
drop comment "cb-deny"`)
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
	client.managementPorts = "80 443 8899"
	fail = true
	if run() == nil || !registered {
		t.Fatal("expected port rollback")
	}
	data, _ := os.ReadFile(filepath.Join(root, accessInputPath))
	if string(data) != accessInput("80 443 8080") {
		t.Fatal("lost old port")
	}
	fail = false
	if run() != nil || reloads != 2 {
		t.Fatal("failed to update port")
	}
	data, _ = os.ReadFile(filepath.Join(root, accessInputPath))
	if !strings.Contains(string(data), "8899") {
		t.Fatal("stale management port")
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
