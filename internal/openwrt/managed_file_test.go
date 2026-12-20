package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 还原旧版进程刚发布正式硬链接就中断的目录状态.
func managedTempLink(t *testing.T, path, name string) string {
	t.Helper()
	alias := filepath.Join(filepath.Dir(path), name)
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	return alias
}

func TestManagedFilePublication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "asset")
	if err := installManagedFile(path, "first"); err != nil {
		t.Fatal(err)
	}
	if err := installManagedFile(path, "other"); !errors.Is(err, os.ErrExist) {
		t.Fatal("expected conflict", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "asset" {
		t.Fatal(files, err)
	}
	f, err := openConfigFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if data, err := os.ReadFile(path); err != nil || string(data) != "first" {
		t.Fatal(string(data), err)
	}
}

func TestManagedFileAccessRestart(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, AccessTablePath)
	if err := installManagedFile(path, accessTable); err != nil {
		t.Fatal(err)
	}
	tmp := managedTempLink(t, path, ".capybara-1234567")
	for range 2 {
		assets := accessChanges{root: root, files: accessFiles("80 443 8080")}
		if err := assets.install(); err != nil {
			t.Fatal(err)
		}
		if data, err := assets.read(AccessTablePath); err != nil || data != accessTable {
			t.Fatal(data, err)
		}
		if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
			t.Fatal("stale temporary link", err)
		}
	}
}

func TestManagedFileWiFiRestart(t *testing.T) {
	_, j, _ := journalFixture(t)
	z := new(testZones)
	c := mockWiFiRecovery(t, z, map[wifiJournal]string{j: "retained"})
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	dir, err := c.wifiJournalDir(false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, j.Name+".json")
	tmp := managedTempLink(t, path, ".capybara-4294967295")
	if got := c.RecoverWiFi(t.Context()); got != WiFiRecovered || len(z.events) == 0 {
		t.Fatal(got, z.events)
	}
	z.events = nil
	if got := c.RetryWiFi(t.Context()); got != WiFiRecovered || len(z.events) != 0 {
		t.Fatal("repeated recovery", got, z.events)
	}
	for _, name := range []string{path, tmp} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
}

func TestManagedFileLimitsAndTimezone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LimitKeepPath)
	if err := installManagedFile(path, limitKeep); err != nil {
		t.Fatal(err)
	}
	link := managedTempLink(t, path, ".capybara-123")
	if trustedLimitFile(path, LimitKeepPath) {
		t.Fatal("accepted linked script on read")
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("read changed file", err)
	}
	if err := checkLimitAsset(path, LimitKeepPath, recoverAsset); err != nil || !trustedLimitFile(path, LimitKeepPath) {
		t.Fatal("failed to recover script", err)
	}
	c := &Client{timezoneRecoveryPath: filepath.Join(dir, "timezone.json")}
	record := timezoneRecord{Running: true, Enabled: true}
	if err := c.saveTimezoneRecord(record); err != nil {
		t.Fatal(err)
	}
	managedTempLink(t, c.timezoneRecoveryPath, ".capybara-246")
	if got, err := c.timezoneRecord(); err != nil || got == nil || *got != record {
		t.Fatal(got, err)
	}
}

func TestManagedFileRecoveryRejectsForeignLinks(t *testing.T) {
	for _, name := range []string{"backup", "third", "writable", "mode", "invalid", "directory", "alias", "overflow"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, AccessTablePath)
			body := accessTable
			if name == "invalid" {
				body += "# external"
			}
			if err := installManagedFile(path, body); err != nil {
				t.Fatal(err)
			}
			temp := ".capybara-1234"
			switch name {
			case "backup":
				temp = "backup"
			case "third":
				managedTempLink(t, path, "backup")
			case "writable":
				if err := os.Chmod(path, 0622); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Chmod(filepath.Dir(path), 0777); err != nil {
					t.Fatal(err)
				}
			case "alias":
				temp = ".capybara-0001234"
			case "overflow":
				temp = ".capybara-4294967296"
			}
			alias := managedTempLink(t, path, temp)
			if _, err := (accessChanges{root: root}).read(AccessTablePath); !errors.Is(err, ErrManagementAccess) {
				t.Fatal("accepted unsafe linked file", err)
			}
			for _, file := range []string{path, alias} {
				if data, err := os.ReadFile(file); err != nil || string(data) != body {
					t.Fatal("foreign file changed", file, err)
				}
			}
		})
	}
}
