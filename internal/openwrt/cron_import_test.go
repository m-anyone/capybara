package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/store"
)

func TestCronImportMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pause")
	for _, pause := range []bool{false, true, true, false, false} {
		if err := pauseImportReboot(path, pause); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(path)
		if pause && (err != nil || info.Mode() != 0600 || info.Size() != 0) || !pause && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(pause, info, err)
		}
	}
	if err := os.WriteFile(path, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	if pauseImportReboot(path, false) == nil || pauseImportReboot(path, true) == nil {
		t.Fatal("accepted foreign marker")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "external" {
		t.Fatal("lost foreign marker", err)
	}
}

func TestCronUpgradeBeforeImport(t *testing.T) {
	s := newTestCron(t)
	s.running, s.enabled = true, true
	next := cronBlock(store.RebootPlan{Enabled: true, Time: "03:00", Days: []int{1, 7}})
	old := strings.Replace(next, scheduledCommand, previousTimedCommand, 1)
	if old == next || strings.Contains(old, importRebootMarker) {
		t.Fatal("missing old guard")
	}
	if err := os.WriteFile(s.path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.upgradeRebootGuard(t.Context(), s.path+".reload"); err != nil {
			t.Fatal(err)
		}
	}
	if body, err := os.ReadFile(s.path); err != nil || string(body) != next || len(s.changes) != 1 || s.changes[0] != "reload" {
		t.Fatal("unexpected upgrade", err, s.changes)
	}
}
