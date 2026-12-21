package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/store"
)

func TestInstallCommand(t *testing.T) {
	testServiceCommand(t, "install", installUsage)
}

func TestUninstallCommand(t *testing.T) {
	testServiceCommand(t, "uninstall", uninstallUsage)
}

func testServiceCommand(t *testing.T, name, help string) {
	t.Helper()
	for _, flag := range []string{"-h", "--help"} {
		var out strings.Builder
		if err := serviceCommand("", store.DefaultPath, []string{name, flag}, &out); err != nil || out.String() != help+"\n" {
			t.Fatal(out.String(), err)
		}
	}
	path := filepath.Join(t.TempDir(), "private", "capybara.db")
	for _, tc := range []struct {
		addr, db string
		args     []string
	}{
		{"", path, []string{name}},
		{":9000", store.DefaultPath, []string{name}},
		{"", store.DefaultPath, []string{name, "extra"}},
	} {
		if err := run(tc.addr, tc.db, tc.args); err == nil || err.Error() != help {
			t.Fatalf("unexpected %s arguments: %+v, %v", name, tc, err)
		}
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal(name, "opened the database", err)
	}
}
