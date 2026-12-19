package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func editJournalFixture(t *testing.T) (*Client, wifiJournal, string) {
	t.Helper()
	c, j, path := journalFixture(t)
	j.Action = "edit"
	j.Edit = &wifiEditJournal{
		Target: wifiZone{Gateway: j.Zone.Gateway, Ports: j.Zone.Ports, Admin: true},
		Before: strings.Repeat("1", 64),
		After:  strings.Repeat("a", 64),
	}
	return c, j, path
}

func TestWiFiEditJournalRestart(t *testing.T) {
	c, j, _ := editJournalFixture(t)
	if x, err := c.pendingWiFiJournal(j.Name); err != nil || x != nil {
		t.Fatalf("first lookup: %+v, %v", x, err)
	}
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	boot := &Client{wifiRoot: c.wifiRoot}
	if x, err := boot.pendingWiFiJournal(j.Name); err != nil || !reflect.DeepEqual(x, &j) {
		t.Fatalf("reopen: %+v, %v", x, err)
	}
	if x, err := boot.pendingWiFiJournal("cbw00000001"); err != nil || x != nil {
		t.Fatalf("other network: %+v, %v", x, err)
	}
	// 相同无线摘要可用于仅修改权限的操作. 上一次编辑中的目标策略仍须完整保留.
	_, next, _ := editJournalFixture(t)
	next.Edit.After = next.Edit.Before
	next.Edit.Target.LAN = true
	if err := boot.saveWiFiJournal(next); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrite: %v", err)
	}
	if err := boot.clearWiFiJournal(next); !errors.Is(err, ErrWiFiConflict) {
		t.Fatalf("stale clear: %v", err)
	}
	if err := boot.clearWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	if err := boot.saveWiFiJournal(next); err != nil {
		t.Fatal(err)
	}
	if rows, err := boot.wifiJournals(); err != nil || !reflect.DeepEqual(rows, []wifiJournal{next}) {
		t.Fatalf("rescan: %+v, %v", rows, err)
	}
}

func TestWiFiEditJournalIntegrity(t *testing.T) {
	c, j, path := editJournalFixture(t)
	if err := c.saveWiFiJournal(j); err != nil {
		t.Fatal(err)
	}
	// 同目录的旧版文件可以独立读取.
	const legacy = `{"action":"delete","name":"cbw01234567","zone":{"gateway":"192.168.244.1","internet":true,"lan":false,"admin":false}}`
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "cbw01234567.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(data)
	if !strings.Contains(raw, `"checksum":"`) {
		t.Fatal("missing edit checksum")
	}
	for _, corrupt := range []string{
		raw[:len(raw)-1],
		strings.Replace(raw, `"admin":false`, `"admin":true`, 1),
		strings.Replace(raw, `"admin":true`, `"admin":false`, 1),
		strings.Replace(raw, j.Edit.After, j.Edit.Before, 1),
		strings.Replace(raw, j.Zone.Ports, "80 443 8081", 1),
	} {
		if err := os.WriteFile(path, []byte(corrupt), 0600); err != nil {
			t.Fatal(err)
		}
		if x, err := c.pendingWiFiJournal(j.Name); !errors.Is(err, os.ErrInvalid) || x != nil {
			t.Fatalf("accepted altered record: %+v, %v", x, err)
		}
		if err := c.clearWiFiJournal(j); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("cleared altered record: %v", err)
		}
		if rows, err := c.wifiJournals(); err == nil || len(rows) != 1 || rows[0].Name != "cbw01234567" || rows[0].Edit != nil {
			t.Fatalf("legacy recovery: %+v, %v", rows, err)
		}
	}
}

func TestWiFiEditJournalValidation(t *testing.T) {
	c, j, _ := editJournalFixture(t)
	if _, err := c.pendingWiFiJournal("../wireless"); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("accepted invalid name: %v", err)
	}
	for _, mutate := range []func(*wifiJournal){
		func(j *wifiJournal) { j.Action = "add" },
		func(j *wifiJournal) { j.Action = "delete" },
		func(j *wifiJournal) { j.Edit = nil },
		func(j *wifiJournal) { j.Edit.After = strings.Repeat("A", 64) },
		func(j *wifiJournal) { j.Edit.Before = strings.Repeat("a", 63) },
		func(j *wifiJournal) { j.Edit.Target.Gateway = "192.168.244.1" },
		func(j *wifiJournal) { j.Edit.Target.Ports = "80 443 65536" },
		func(j *wifiJournal) { j.Edit.Target.Ports = "80 443 22 8080" },
	} {
		next, edit := j, *j.Edit
		next.Edit = &edit
		mutate(&next)
		if err := c.saveWiFiJournal(next); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("accepted invalid edit: %+v, %v", next, err)
		}
	}
}
