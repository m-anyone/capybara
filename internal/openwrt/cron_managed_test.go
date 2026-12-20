package openwrt

import (
	"os"
	"slices"
	"strings"
	"testing"

	"capybara/internal/store"
)

func TestCronProtectUnknownSection(t *testing.T) {
	s := newTestCron(t)
	p := store.DefaultRebootPlan()
	p.Enabled = true
	current := cronBlock(p)
	for _, body := range []string{
		"# BEGIN capybara-reboot-v1\n9 23 * * 3,0 /sbin/reboot\n# END capybara-reboot-v1\n",
		strings.Replace(current, scheduledCommand, "/sbin/reboot", 1),
		strings.Replace(current, scheduledCommand, scheduledCommand+"; echo changed", 1),
	} {
		if err := os.WriteFile(s.path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.read(t.Context()); err != ErrCronConflict {
			t.Fatal("unexpected read result", err)
		}
		if err := s.edit(t.Context(), store.DefaultRebootPlan(), p); err != ErrCronConflict {
			t.Fatal("unexpected write result", err)
		}
		if got, err := os.ReadFile(s.path); err != nil || string(got) != body || len(s.changes) != 0 {
			t.Fatal("changed unsupported section", err, s.changes)
		}
	}
}

func TestCronMissingCommandAllowsDisable(t *testing.T) {
	ctx := t.Context()
	for _, missing := range []string{"/usr/bin/ucode", "/usr/bin/logger", "/bin/date", "/sbin/reboot"} {
		s := newTestCron(t)
		s.enabled, s.running = true, true
		stat := s.client.stat
		s.client.stat = func(path string) (os.FileInfo, error) {
			if path == missing {
				return nil, os.ErrNotExist
			}
			return stat(path)
		}
		p := store.DefaultRebootPlan()
		p.Enabled = true
		if err := os.WriteFile(s.path, []byte(cronBlock(p)), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.read(ctx); err != ErrCronMissing {
			t.Fatalf("missing %s: %v", missing, err)
		}
		if err := s.edit(ctx, p, p); err != ErrCronMissing {
			t.Fatalf("accepted missing %s: %v", missing, err)
		}
		if err := s.edit(ctx, p, store.DefaultRebootPlan()); err != nil || !slices.Equal(s.changes, []string{"reload"}) {
			t.Fatal("disable failed", missing, err, s.changes)
		}
	}
}
