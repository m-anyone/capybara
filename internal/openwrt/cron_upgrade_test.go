package openwrt

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"capybara/internal/store"
)

const legacySchedule = "# BEGIN capybara-reboot-v1\n9 23 * * 3,0 /sbin/reboot\n# END capybara-reboot-v1\n"

func TestCronUpgradeBackup(t *testing.T) {
	p := store.RebootPlan{Enabled: true, Time: "23:09", Days: []int{3, 7}}
	current := cronBlock(p)
	other := "1 2 * * * /sbin/reboot\r\n"
	for _, valid := range []string{legacySchedule, current} {
		if !ValidManagedCrontab([]byte(valid)) || ValidManagedCrontab([]byte(valid+other)) {
			t.Fatal("expected a single canonical managed block")
		}
		got, err := UpgradeManagedCrontab([]byte(other + valid + other))
		if err != nil || string(got) != other+current+other {
			t.Fatal("upgrade changed unrelated tasks", err)
		}
	}
	if got, err := UpgradeManagedCrontab([]byte(other)); err != nil || string(got) != other {
		t.Fatal("unexpected change to unmanaged crontab", err)
	}
	for _, invalid := range []string{
		legacySchedule + current, strings.Replace(legacySchedule, legacyCronEnd, cronEnd, 1),
		strings.Replace(legacySchedule, legacyCronCommand, scheduledCommand, 1),
		strings.Replace(current, scheduledCommand, legacyCronCommand, 1),
		strings.Replace(legacySchedule, legacyCronCommand, legacyCronCommand+" now", 1),
		strings.Replace(current, scheduledCommand, scheduledCommand+"; echo changed", 1),
	} {
		if _, err := UpgradeManagedCrontab([]byte(invalid)); err != ErrCronConflict || ValidManagedCrontab([]byte(invalid)) {
			t.Fatal("accepted conflicting or altered schedule")
		}
	}
}

func TestCronUpgradePreservesState(t *testing.T) {
	ctx := t.Context()
	const other = "8 0 * * * /sbin/reboot\n"
	for _, tc := range []struct {
		state cronState
		pause string
		want  []string
	}{
		{cronState{running: true, enabled: true}, "", []string{"reload"}},
		{cronState{running: true}, "", []string{"reload"}},
		{cronState{enabled: true}, "", nil},
		{cronState{}, "", nil},
		{cronState{running: true, enabled: true}, "# ", nil},
	} {
		s := newTestCron(t)
		s.cronState = tc.state
		// 同时存在 SQLite 旧值时以 crontab 为准, 保留原时间格式与星期顺序.
		at := tc.pause + "09\t23 * * 0,3 "
		old := other + legacyCronBegin + "\r\n" + at + legacyCronCommand + "\r\n" + legacyCronEnd
		want := other + cronBegin + "\r\n" + at + scheduledCommand + "\r\n" + cronEnd
		if err := os.WriteFile(s.path, []byte(old), 0600); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := s.save(ctx, store.DefaultRebootPlan(), true); err != nil {
				t.Fatal("migration failed", err)
			}
		}
		if s.cronState != tc.state || !slices.Equal(s.changes, tc.want) {
			t.Fatalf("state %+v, changes %v", s.cronState, s.changes)
		}
		if got, err := os.ReadFile(s.path); err != nil || string(got) != want {
			t.Fatal("lost original schedule", err)
		}
	}
}

func TestCronUpgradeRollbackAndRepair(t *testing.T) {
	s := newTestCron(t)
	s.enabled, s.running = true, true
	ctx := t.Context()
	if err := os.WriteFile(s.path, []byte(legacySchedule), 0600); err != nil {
		t.Fatal(err)
	}
	s.fail = func(action string) bool { s.fail = nil; return action == "reload" }
	if err := s.save(ctx, store.DefaultRebootPlan(), true); err != ErrCronStopped {
		t.Fatal("expected reload failure", err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != legacySchedule {
		t.Fatal("rollback lost old plan", err)
	}
	p, err := s.read(ctx)
	if err != ErrCronPending || !p.Enabled || p.Time != "23:09" || !slices.Equal(p.Days, []int{3, 7}) {
		t.Fatal("missing repair state", err, p)
	}
	if err := s.save(ctx, p, false); err != nil {
		t.Fatal("repair failed", err)
	}
	if got, err := s.read(ctx); err != nil || !reflect.DeepEqual(p, got) {
		t.Fatal("unexpected repaired plan", err, got)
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
		if err := s.save(ctx, p, false); err != ErrCronMissing {
			t.Fatalf("accepted missing %s: %v", missing, err)
		}
		p.Enabled = false
		if err := s.save(ctx, p, false); err != nil || !slices.Equal(s.changes, []string{"reload"}) {
			t.Fatal("disable failed", missing, err, s.changes)
		}
	}
}
