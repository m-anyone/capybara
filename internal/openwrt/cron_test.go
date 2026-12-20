package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"capybara/internal/store"
)

type cronInactive struct{}

func (cronInactive) Error() string { return "inactive" }
func (cronInactive) ExitCode() int { return 1 }

type testCron struct {
	cronManager
	cronState
	missing bool
	changes []string
	fail    func(action string) bool
}

// 仅在私有临时目录修改任务表. 进程替身拒绝固定服务入口以外的调用.
func newTestCron(t *testing.T) *testCron {
	t.Helper()
	c := New()
	dir := t.TempDir()
	s := &testCron{cronManager: cronManager{client: c, path: filepath.Join(dir, "root")}}
	c.timezoneCronPath = s.path
	c.timezoneRecoveryPath = filepath.Join(dir, "timezone.json")
	const executable = "fake-service"
	if err := os.WriteFile(filepath.Join(dir, executable), nil, 0700); err != nil {
		t.Fatal(err)
	}
	c.stat = func(path string) (os.FileInfo, error) {
		if !slices.Contains([]string{cronService, "/usr/sbin/crond", "/sbin/reboot", "/usr/bin/ucode", "/usr/bin/logger", "/bin/date", "/usr/bin/capybara"}, path) {
			t.Fatal("unexpected probe", path)
		}
		if s.missing {
			return nil, os.ErrNotExist
		}
		return os.Stat(filepath.Join(dir, executable))
	}
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path != cronService || len(cmd.Args) != 2 {
			t.Fatal("unexpected command", cmd.Args)
		}
		action := cmd.Args[1]
		if action == "running" || action == "enabled" {
			if action == "running" && !s.running || action == "enabled" && !s.enabled {
				return cronInactive{}
			}
			return nil
		}
		s.changes = append(s.changes, action)
		if s.fail != nil && s.fail(action) {
			return errors.New("service command failed")
		}
		switch action {
		case "enable":
			s.enabled = true
		case "disable":
			s.enabled = false
		case "start", "reload", "restart":
			s.running = true
		case "stop":
			s.running = false
		default:
			t.Fatal("unexpected action", action)
		}
		return nil
	}
	return s
}

func TestCronService(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	p := store.DefaultRebootPlan()
	if err := s.edit(ctx, store.DefaultRebootPlan(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created default task")
	}
	const other = "# my scheduled task\n12 1 * * * /usr/bin/other"
	if err := os.WriteFile(s.path, []byte(other), 0600); err != nil {
		t.Fatal(err)
	}
	p.Enabled, p.Time, p.Days = true, "23:59", []int{4, 7}
	if err := s.edit(ctx, store.DefaultRebootPlan(), p); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.changes, []string{"enable", "start"}) {
		t.Fatal(s.changes)
	}
	if got, err := s.read(ctx); err != nil || !reflect.DeepEqual(got, p) {
		t.Fatal(got, err)
	}
	if err := s.edit(ctx, p, p); err != nil || len(s.changes) != 2 {
		t.Fatal("unchanged plan", err, s.changes)
	}
	if err := s.reloadTimezone(ctx); err != nil || s.changes[2] != "restart" {
		t.Fatal("timezone", err, s.changes)
	}

	s.running = false
	if got, err := s.read(ctx); !errors.Is(err, ErrCronStopped) || !reflect.DeepEqual(got, p) {
		t.Fatal("lost stored plan", got, err)
	}
	if err := s.reloadTimezone(ctx); err != nil || len(s.changes) != 3 {
		t.Fatal("started stopped cron")
	}
	if err := s.edit(ctx, p, p); err != nil || !s.running {
		t.Fatal("retry", err)
	}
	s.enabled = false
	if _, err := s.read(ctx); !errors.Is(err, ErrCronStopped) {
		t.Fatal("autostart", err)
	}
	if err := s.edit(ctx, p, p); err != nil || !s.enabled {
		t.Fatal("repair autostart", err)
	}
	original := p
	p.Enabled = false
	if err := s.edit(ctx, original, p); err != nil || !s.running || !s.enabled || s.changes[len(s.changes)-1] != "reload" {
		t.Fatal("disabled unrelated tasks", err, s.changes)
	}
	got, err := os.ReadFile(s.path)
	if err != nil || string(got) != other+"\n"+cronBlock(p) {
		t.Fatal("unexpected crontab", string(got), err)
	}
	if err := s.reloadTimezone(ctx); err != nil || len(s.changes) != 6 {
		t.Fatal("restarted unrelated cron")
	}
}

func TestCronMissing(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	s.missing = true
	p := store.RebootPlan{Time: "08:05", Days: []int{7}}
	if err := s.edit(ctx, store.DefaultRebootPlan(), p); err != nil {
		t.Fatal(err)
	}
	if got, err := s.read(ctx); err != nil || !reflect.DeepEqual(got, p) {
		t.Fatal(got, err)
	}
	paused := p
	p.Enabled = true
	if err := s.edit(ctx, paused, p); err != ErrCronMissing {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path, []byte(cronBlock(p)), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.read(ctx); err != ErrCronMissing || !reflect.DeepEqual(got, p) {
		t.Fatal(got, err)
	}
	if err := s.edit(ctx, p, paused); err != nil {
		t.Fatal("disable with missing cron", err)
	}
}

func TestCronRollback(t *testing.T) {
	ctx := t.Context()
	p := store.DefaultRebootPlan()
	p.Enabled = true
	s := newTestCron(t)
	s.fail = func(action string) bool { return action == "start" }
	if err := s.edit(ctx, store.DefaultRebootPlan(), p); err != ErrCronStopped || s.running || s.enabled {
		t.Fatal("startup rollback", err, s.changes)
	}
	if _, err := os.Stat(s.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rollback left new crontab")
	}
	s.fail = nil
	if err := s.edit(ctx, store.DefaultRebootPlan(), p); err != nil {
		t.Fatal(err)
	}
	original := p
	prev := cronBlock(p)
	p.Time = "17:17"
	s.fail = func(action string) bool { s.fail = nil; return action == "reload" }
	if err := s.edit(ctx, original, p); err != ErrCronStopped {
		t.Fatal("reload failure", err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != prev {
		t.Fatal("lost original crontab")
	}
	s.fail = func(action string) bool {
		if err := os.WriteFile(s.path, []byte("# concurrent edit\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return true
	}
	if err := s.edit(ctx, original, p); err != ErrCronRollback {
		t.Fatal("missing conflict", err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != "# concurrent edit\n" {
		t.Fatal("overwrote concurrent change")
	}
}

func TestCronSafety(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	if err := s.edit(ctx, store.DefaultRebootPlan(), store.RebootPlan{Enabled: true, Time: "04:00\n", Days: []int{1}}); err != ErrCronConflict {
		t.Fatal("invalid time", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.edit(canceled, store.DefaultRebootPlan(), store.DefaultRebootPlan()); err != context.Canceled {
		t.Fatal("canceled", err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(s.path), "fake-service"), s.path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.read(ctx); err == nil {
		t.Fatal("followed symlink")
	}
	s = newTestCron(t)
	if err := os.WriteFile(s.path, []byte(cronBegin+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.edit(ctx, store.DefaultRebootPlan(), store.DefaultRebootPlan()); err != ErrCronConflict {
		t.Fatal("write accepted malformed schedule", err)
	}
	if err := s.reloadTimezone(ctx); err != nil || len(s.changes) != 0 {
		t.Fatal("timezone change touched malformed schedule", err)
	}
	if err := os.WriteFile(s.path, []byte(strings.Repeat("a", maxResponse+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.read(ctx); err == nil {
		t.Fatal("accepted oversized task file")
	}
}

func TestCronConcurrentSave(t *testing.T) {
	s := newTestCron(t)
	ctx := t.Context()
	original := store.DefaultRebootPlan()
	plans := []store.RebootPlan{{Enabled: true, Time: "23:00", Days: []int{4}}, {Enabled: true, Time: "01:30", Days: []int{2, 7}}}
	results := make(chan error, len(plans))
	for _, p := range plans {
		go func() { results <- s.edit(ctx, original, p) }()
	}
	conflicts := 0
	for range plans {
		if err := <-results; errors.Is(err, ErrRebootPlanChanged) {
			conflicts++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if conflicts != 1 || !slices.Equal(s.changes, []string{"enable", "start"}) {
		t.Fatalf("expected one successful edit, conflicts=%d, actions=%v", conflicts, s.changes)
	}
	got, err := s.read(ctx)
	if err != nil || (!reflect.DeepEqual(got, plans[0]) && !reflect.DeepEqual(got, plans[1])) {
		t.Fatal("concurrent editors corrupted the managed task", got, err)
	}
}
