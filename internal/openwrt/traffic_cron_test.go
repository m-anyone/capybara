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
	target := archiveTarget{Path: store.DefaultPath}
	const other = "17 2 * * * /usr/bin/other"
	if err := os.WriteFile(s.path, []byte(other), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if issue, err := s.ensureTraffic(ctx, target, true, ""); err != nil || issue != (ArchiveSchedule{}) {
			t.Fatal(issue, err)
		}
	}
	if !slices.Equal(s.changes, []string{"enable", "start"}) {
		t.Fatal("repeated startup", s.changes)
	}
	if err := s.reloadTimezone(ctx); err != nil || len(s.changes) != 3 || s.changes[2] != "restart" {
		t.Fatal("timezone", err, s.changes)
	}
	s.running = false
	if issue, err := s.ensureTraffic(ctx, target, true, ""); err != nil || !s.running || issue.Reason != "" {
		t.Fatal("restart", issue, err)
	}
	const path = "/etc/卡皮巴拉 data/store.db"
	target.Path = path
	if issue, err := s.ensureTraffic(ctx, target, true, ""); err != nil || issue.Reason != "conflict" || len(s.changes) != 4 {
		t.Fatal("another database", issue, err, s.changes)
	}
	// 管理员移除原有计划后才可接管新路径.
	if err := os.WriteFile(s.path, []byte(other), 0600); err != nil {
		t.Fatal(err)
	}
	if issue, err := s.ensureTraffic(ctx, target, true, ""); err != nil || issue.Reason != "" || len(s.changes) != 5 || s.changes[4] != "reload" {
		t.Fatal("path reload", issue, err, s.changes)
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
	go func() {
		_, err := s.ensureTraffic(ctx, archiveTarget{Path: store.DefaultPath}, true, "")
		result <- err
	}()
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
		if issue, err := s.ensureTraffic(ctx, archiveTarget{Path: path}, true, ""); err != nil || issue.Reason != "config" {
			t.Fatalf("accepted %q: %v, %v", path, issue, err)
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
		if issue, err := s.ensureTraffic(ctx, archiveTarget{Path: store.DefaultPath}, true, ""); err != nil || issue.Reason != "conflict" {
			t.Fatalf("malformed task: %s: %v, %v", bad, issue, err)
		}
		if got, err := os.ReadFile(s.path); err != nil || string(got) != bad || len(s.changes) > 0 {
			t.Fatal("changed malformed task", err, s.changes)
		}
	}
}

func TestTrafficCronRollback(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	target := archiveTarget{Path: store.DefaultPath}
	original := "# user\n" + cronBlock(store.RebootPlan{Enabled: true, Time: "23:09", Days: []int{3, 7}})
	if err := os.WriteFile(s.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	s.missing = true
	if issue, err := s.ensureTraffic(ctx, target, true, ""); err != nil || issue.Reason != "missing" {
		t.Fatal("missing service", issue, err)
	}
	s.missing = false
	s.fail = func(action string) bool { return action == "start" }
	failed, err := s.ensureTraffic(ctx, target, true, "")
	if err != ErrCronStopped || failed.Reason != "apply" || !ValidRevision(failed.Revision) || s.running || s.enabled {
		t.Fatal("start failure", s.changes, failed, err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != original {
		t.Fatal("lost user tasks", err)
	}
	s.fail = nil
	if issue, err := s.ensureTraffic(ctx, target, true, failed.Revision); err != nil || issue.Reason != "" || !s.running || !s.enabled {
		t.Fatal("retry", issue, err)
	}
	if err := os.WriteFile(s.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	s.fail = func(action string) bool {
		if action == "reload" {
			if err := os.WriteFile(s.path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return false
	}
	if issue, err := s.ensureTraffic(ctx, target, true, ""); err != ErrTrafficSetupChanged || issue.Reason != "absent" {
		t.Fatal("concurrent change", issue, err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != original {
		t.Fatal("overwrote concurrent change", err)
	}
}
