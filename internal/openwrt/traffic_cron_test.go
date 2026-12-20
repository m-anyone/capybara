package openwrt

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"capybara/internal/store"
)

func TestTrafficCronInstallAndReload(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	const other = "17 2 * * * /usr/bin/other"
	if err := os.WriteFile(s.path, []byte(other), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.ensureTraffic(ctx, store.DefaultPath); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(s.changes, []string{"enable", "start"}) {
		t.Fatal("repeated startup", s.changes)
	}
	if err := s.reloadTimezone(ctx); err != nil || len(s.changes) != 3 || s.changes[2] != "restart" {
		t.Fatal("timezone", err, s.changes)
	}
	s.running = false
	if err := s.ensureTraffic(ctx, store.DefaultPath); err != nil || !s.running {
		t.Fatal("restart", err)
	}
	const path = "/etc/卡皮巴拉 data/store.db"
	if err := s.ensureTraffic(ctx, path); err != nil || len(s.changes) != 5 || s.changes[4] != "reload" {
		t.Fatal("path reload", err, s.changes)
	}
	const entry = `15 3 * * * /usr/bin/capybara -db '/etc/卡皮巴拉 data/store.db' archive-traffic 2>&1 | /usr/bin/logger -p user.info -t "capybara[$$]" # capybara-traffic-v1`
	if got, err := os.ReadFile(s.path); err != nil || string(got) != other+"\n"+entry+"\n" {
		t.Fatal("unexpected task", string(got), err)
	}
	// 独立模拟 crond 唤起的 shell, 用 printf 和 cat 核对传参.
	command := strings.TrimPrefix(entry, "15 3 * * * ")
	command = strings.NewReplacer("/usr/bin/capybara", `printf '%s\n'`, `/usr/bin/logger -p user.info -t "capybara[$$]"`, "cat").Replace(command)
	if got, err := exec.Command("/bin/sh", "-c", command).CombinedOutput(); err != nil || string(got) != "-db\n"+path+"\narchive-traffic\n" {
		t.Fatal("command arguments", string(got), err)
	}
}

func TestTrafficCronWithRebootPlan(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	p := store.RebootPlan{Enabled: true, Time: "06:30", Days: []int{7}}
	result := make(chan error, 2)
	go func() { result <- s.ensureTraffic(ctx, store.DefaultPath) }()
	go func() { result <- s.edit(ctx, store.DefaultRebootPlan(), p) }()
	for range 2 {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(s.changes, []string{"enable", "start", "reload"}) {
		t.Fatal(s.changes)
	}
	file, section, err := s.load()
	if err != nil || !section.plan.Enabled || section.plan.Time != p.Time {
		t.Fatal("lost plan", err)
	}
	if entry, err := trafficCronEntry(file.body); err != nil || entry == "" {
		t.Fatal("lost archive task", err)
	}
}

func TestTrafficCronSafety(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	for _, path := range []string{"", "db", "/", "/../db", "/d\nb", "/d%ab", "/d' ; true", "/$(id)", "/d\x00b"} {
		if err := s.ensureTraffic(ctx, path); err != ErrCronConflict {
			t.Fatalf("accepted %q: %v", path, err)
		}
	}
	line := trafficCronPrefix + store.DefaultPath + trafficCronSuffix
	for _, bad := range []string{
		line + "\n" + line, "# " + line, strings.Replace(line, "15 3", "30 4", 1),
		strings.Replace(line, "-v1", "-v2", 1), strings.Replace(line, "2>&1", "; echo changed", 1),
		strings.Replace(line, store.DefaultPath, "/etc/db' extra '", 1),
	} {
		if err := os.WriteFile(s.path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.ensureTraffic(ctx, store.DefaultPath); err != ErrCronConflict {
			t.Fatalf("malformed task: %s: %v", bad, err)
		}
		if got, err := os.ReadFile(s.path); err != nil || string(got) != bad || len(s.changes) > 0 {
			t.Fatal("changed malformed task", err, s.changes)
		}
	}
}

func TestTrafficCronRollback(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	original := "# user\n" + cronBlock(store.RebootPlan{Enabled: true, Time: "23:09", Days: []int{3, 7}})
	if err := os.WriteFile(s.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	s.missing = true
	if err := s.ensureTraffic(ctx, store.DefaultPath); err != ErrCronMissing {
		t.Fatal("missing service", err)
	}
	s.missing = false
	s.fail = func(action string) bool { return action == "start" }
	if err := s.ensureTraffic(ctx, store.DefaultPath); err != ErrCronStopped || s.running || s.enabled {
		t.Fatal("start failure", s.changes, err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != original {
		t.Fatal("lost user tasks", err)
	}
	s.fail = nil
	if err := s.ensureTraffic(ctx, store.DefaultPath); err != nil || !s.running || !s.enabled {
		t.Fatal("retry", err)
	}
	s.fail = func(action string) bool {
		if action == "reload" {
			if err := os.WriteFile(s.path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return false
	}
	if err := s.ensureTraffic(ctx, "/etc/other/store.db"); err != ErrCronConflict {
		t.Fatal("concurrent change", err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != original {
		t.Fatal("overwrote concurrent change", err)
	}
}
