package openwrt

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestCronUpgradeGuard(t *testing.T) {
	if strings.Contains(scheduledCommand, "/etc/capybara-reboot.pending") {
		t.Fatal("unexpected legacy marker")
	}
	// 同一条命令可能也出现在其它计划内. 只修改唯一的受管段, 保留用户的原始格式.
	before := "0 1 * * * " + previousScheduledCommand + "\n" + cronBegin + "\r\n"
	after := " \r\n" + cronEnd + "\r\n# other task"
	for _, tc := range []struct {
		name, prefix, command string
		running               bool
		changes               []string
	}{
		{"running", "", previousScheduledCommand, true, []string{"reload"}},
		{"legacy marker", "", previousTimedCommand, true, []string{"reload"}},
		{"stopped", "", previousScheduledCommand, false, nil},
		{"paused", "# ", previousScheduledCommand, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestCron(t)
			s.running = tc.running
			body := before + tc.prefix + "09\t23 * * 0,3 "
			if err := os.WriteFile(s.path, []byte(body+tc.command+after), 0600); err != nil {
				t.Fatal(err)
			}
			marker := s.path + ".pending"
			for range 2 {
				if err := s.upgradeRebootGuard(t.Context(), marker); err != nil {
					t.Fatal(err)
				}
				if got, err := os.ReadFile(s.path); err != nil || string(got) != body+scheduledCommand+after {
					t.Fatal("unexpected cron edit", err)
				}
				if !slices.Equal(s.changes, tc.changes) || s.running != tc.running || s.enabled {
					t.Fatalf("unexpected cron changes: %v", s.changes)
				}
				if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("upgrade marker not cleared", err)
				}
			}
		})
	}
}

func TestCronUpgradeGuardConflict(t *testing.T) {
	s := newTestCron(t)
	s.running = true
	old := cronBegin + "\n0 4 * * * " + previousScheduledCommand + "\n" + cronEnd + "\n"
	for _, body := range []string{
		old + old, old + cronBegin, strings.Replace(old, "0 4", "0 24", 1),
		strings.Replace(old, previousScheduledCommand, previousScheduledCommand+"; echo extra", 1),
	} {
		if err := os.WriteFile(s.path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.upgradeRebootGuard(t.Context(), s.path+".pending"); !errors.Is(err, ErrCronConflict) {
			t.Fatal("expected conflict", err)
		}
		if got, err := os.ReadFile(s.path); err != nil || string(got) != body || len(s.changes) > 0 {
			t.Fatal("changed unknown schedule", err, s.changes)
		}
	}
}

func TestCronUpgradeGuardRecovery(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.running, s.enabled = true, true
	marker := s.path + ".pending"
	old := cronBegin + "\n0 4 * * * " + previousScheduledCommand + "\n" + cronEnd + "\n"
	if err := os.WriteFile(s.path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	// 首次重载失败, 恢复旧任务表和服务, 重新启动后再尝试升级.
	s.fail = func(action string) bool { s.fail = nil; return action == "reload" }
	if err := s.upgradeRebootGuard(ctx, marker); !errors.Is(err, ErrCronStopped) {
		t.Fatal("missing reload error", err)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != old || !slices.Equal(s.changes, []string{"reload", "reload"}) {
		t.Fatal("rollback", err, s.changes)
	}
	if err := s.upgradeRebootGuard(ctx, marker); err != nil {
		t.Fatal(err)
	}
	// 模拟任务表已替换, 重载前进程退出. 下一次启动补做一次重载.
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.changes = nil
	for range 2 {
		if err := s.upgradeRebootGuard(ctx, marker); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(s.changes, []string{"reload"}) {
		t.Fatal("interrupted upgrade", s.changes)
	}
}
