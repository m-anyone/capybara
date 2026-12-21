package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"capybara/internal/layout"
)

func journalFixture(t *testing.T) (*Client, wifiJournal, string) {
	t.Helper()
	c := &Client{wifiRoot: t.TempDir()}
	j := wifiJournal{Action: "add", Name: "cbw1234abcd", Zone: wifiZone{
		Gateway: "192.168.241.1", Ports: "80 443 8080", Internet: true,
	}}
	return c, j, filepath.Join(c.wifiRoot, "etc/capybara/wifi-pending", j.Name+".json")
}

func TestWiFiJournalRestart(t *testing.T) {
	c, j, path := journalFixture(t)
	if got, err := c.wifiJournals(); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{filepath.Dir(path): 0700, path: 0600} {
		if info, err := os.Lstat(name); err != nil || info.Mode().Perm() != want {
			t.Fatalf("mode: %v %v", info, err)
		}
	}
	// 重启后读到上一次操作. 同一网段的新操作需等原记录清理完毕.
	again := &Client{wifiRoot: c.wifiRoot}
	next := j
	next.Action, next.Zone.Ports = "delete", ""
	if err := again.saveWiFiJournal(next); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected existing journal: %v", err)
	}
	if err := again.clearWiFiJournal(next); !errors.Is(err, ErrWiFiConflict) {
		t.Fatalf("stale clear: %v", err)
	}
	if got, err := again.wifiJournals(); err != nil || !slices.Equal(got, []wifiJournal{j}) {
		t.Fatalf("reopen: %v %v", got, err)
	}
	for range 2 {
		if err := again.clearWiFiJournal(j); err != nil {
			t.Fatal(err)
		}
	}
	if err := again.saveWiFiJournal(next); err != nil {
		t.Fatal(err)
	}
	if got, err := c.wifiJournals(); err != nil || !slices.Equal(got, []wifiJournal{next}) {
		t.Fatalf("reused journal: %v %v", got, err)
	}
}

func TestWiFiJournalDirectoryMigration(t *testing.T) {
	c, j, path := journalFixture(t)
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(c.wifiRoot, layout.Dir), 0755); err != nil {
		t.Fatal(err)
	}
	if err := layout.PrepareData(c.wifiRoot, true); err != nil {
		t.Fatal(err)
	}
	if got, err := c.wifiJournals(); err != nil || !slices.Equal(got, []wifiJournal{j}) {
		t.Fatal(got, err)
	}
	if err := c.clearWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("old record still present", err)
	}
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(c.wifiRoot, layout.Dir), 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := c.wifiJournals(); err == nil || c.clearWiFiJournal(j) == nil {
		t.Fatal("accepted a writable parent of the data directory")
	}
}

func TestWiFiJournalIntegrity(t *testing.T) {
	c, j, path := journalFixture(t)
	other := j
	other.Name, other.Action, other.Zone.Ports = "cbw1234abce", "delete", "80 443"
	for _, op := range []wifiJournal{j, other} {
		if err := c.saveWiFiJournal(op); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(data)
	for _, malformed := range []string{
		raw[:len(raw)/2], raw + strings.Repeat(" ", 2048),
		strings.Replace(raw, j.Name, other.Name, 1),
		strings.Replace(raw, "add", "unknown", 1),
		strings.Replace(raw, "80 443 8080", "80 443 65536", 1),
		strings.Replace(raw, j.Zone.Gateway, "0.0.0.0", 1),
		`{"action":"delete",` + raw[1:],
		`{"extra":"field",` + raw[1:],
	} {
		if err := os.WriteFile(path, []byte(malformed), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := c.wifiJournals(); err == nil || !slices.Equal(got, []wifiJournal{other}) {
			t.Fatalf("expected independent results: %v %v", got, err)
		}
		if err := c.clearWiFiJournal(j); err == nil {
			t.Fatal("accepted altered journal")
		}
	}
	j.Name = "../network"
	if c.saveWiFiJournal(j) == nil || c.clearWiFiJournal(j) == nil {
		t.Fatal("accepted invalid name")
	}
}

func TestWiFiJournalProtection(t *testing.T) {
	for _, entry := range []string{"etc", "etc/capybara", "etc/capybara/wifi-pending", "file"} {
		for _, mode := range []string{"symlink", "writable", "hardlink"} {
			if mode == "hardlink" && entry != "file" {
				continue
			}
			t.Run(entry+"/"+mode, func(t *testing.T) {
				c, j, path := journalFixture(t)
				if err := c.saveWiFiJournal(j); err != nil {
					t.Fatal(err)
				}
				if entry != "file" {
					path = filepath.Join(c.wifiRoot, entry)
				}
				var err error
				switch mode {
				case "symlink":
					if err = os.Rename(path, path+".real"); err == nil {
						err = os.Symlink(path+".real", path)
					}
				case "writable":
					err = os.Chmod(path, 0777)
				case "hardlink":
					err = os.Link(path, path+".link")
				}
				if err != nil {
					t.Fatal(err)
				}
				if got, err := c.wifiJournals(); err == nil || len(got) != 0 {
					t.Fatalf("unsafe journal: %v %v", got, err)
				}
				if c.saveWiFiJournal(j) == nil || c.clearWiFiJournal(j) == nil {
					t.Fatal("accepted unsafe path")
				}
			})
		}
	}
}

func TestSyncWiFiConfig(t *testing.T) {
	c, _, _ := journalFixture(t)
	dir := filepath.Join(c.wifiRoot, "etc/config")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	packages := []string{"network", "dhcp", "firewall", "wireless"}
	for _, name := range packages {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("uci"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.syncWiFiConfig(packages...); err != nil {
		t.Fatal(err)
	}
	if c.syncWiFiConfig("./network") == nil {
		t.Fatal("accepted invalid package")
	}
	path := filepath.Join(dir, "wireless")
	if err := os.Rename(path, path+".real"); err != nil {
		t.Fatal(err)
	}
	if c.syncWiFiConfig("wireless") == nil {
		t.Fatal("accepted missing file")
	}
	if err := os.Symlink(path+".real", path); err != nil {
		t.Fatal(err)
	}
	if c.syncWiFiConfig("wireless") == nil {
		t.Fatal("accepted symlink")
	}
}
