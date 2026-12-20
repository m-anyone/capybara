package openwrt

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"capybara/internal/diagnostics"
	"capybara/internal/store"
)

func testZoneCron(t *testing.T) (*testCron, *zoneState, zoneSetting) {
	t.Helper()
	s := newTestCron(t)
	s.enabled, s.running = true, true
	plan := store.DefaultRebootPlan()
	plan.Enabled = true
	if err := os.WriteFile(s.path, []byte(cronBlock(plan)), 0600); err != nil {
		t.Fatal(err)
	}
	old := zoneSetting{"Asia/Shanghai", "CST-8"}
	next := zoneSetting{"UTC", "GMT0"}
	return s, mockCronZone(t, s, old, next, false), next
}

// 进程在旧 crond 停止后退出. 新客户端只凭本次开机的记录继续恢复.
func TestTimezoneRecoveryAfterServiceRestart(t *testing.T) {
	for _, tc := range []string{"restore", "staged", "external edit", "cron only"} {
		t.Run(tc, func(t *testing.T) {
			s, state, next := testZoneCron(t)
			c := s.client
			old := state.zoneSetting
			s.fail = func(action string) bool {
				s.running = false
				return true
			}
			ctx := t.Context()
			var err error
			if tc == "cron only" {
				err = c.ReloadCronTimezone(ctx)
			} else {
				err = c.SetTimezone(ctx, Revision(old), next.Name)
			}
			if !errors.Is(err, ErrTimezonePending) {
				t.Fatal("missing recovery", err)
			}
			if info, err := os.Stat(c.timezoneRecoveryPath); err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("missing private record", err)
			}
			fresh := New()
			fresh.timezoneCronPath, fresh.timezoneRecoveryPath = c.timezoneCronPath, c.timezoneRecoveryPath
			fresh.run, fresh.stat = c.run, c.stat
			s.fail = nil
			var logs bytes.Buffer
			ctx = diagnostics.New(&logs, &logs).Context(ctx)
			if tc == "staged" {
				state.zoneSetting, state.Pending = next, true
				if err := fresh.RecoverTimezone(ctx); !errors.Is(err, ErrTimezonePending) || state.zoneSetting != next {
					t.Fatal("staged configuration changed", err)
				}
				state.Pending = false
			}
			want := old
			var wantErr error
			if tc == "external edit" {
				want = zoneSetting{"Europe/London", londonRule}
				state.zoneSetting = want
				wantErr = ErrTimezoneConflict
			}
			if err := fresh.RecoverTimezone(ctx); !errors.Is(err, wantErr) || !s.running || !s.enabled || state.zoneSetting != want || !state.Active {
				t.Fatalf("err=%v state=%+v cron=%+v", err, state, s.cronState)
			}
			if _, err := os.Stat(fresh.timezoneRecoveryPath); !os.IsNotExist(err) {
				t.Fatal("unfinished recovery", err)
			}
			n := len(s.changes)
			if err := fresh.RecoverTimezone(ctx); err != nil || len(s.changes) != n {
				t.Fatal("repeated restore", err, s.changes)
			}
			if strings.Contains(logs.String(), `"result":"recovered"`) != (wantErr == nil) {
				t.Fatal(logs.String())
			}
		})
	}
}

// 导入写入和反向回滚都以原配置为恢复目标, 包括服务被停下后首次恢复也失败的情况.
func TestImportTimezoneCronRecovery(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		for _, deferred := range []bool{false, true} {
			s, state, next := testZoneCron(t)
			old := state.zoneSetting
			from, to := old, next
			if rollback {
				from, to = next, old
				state.zoneSetting = next
			}
			run := s.client.run
			s.client.run = func(cmd *exec.Cmd) error {
				if slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", zoneWriteCode}) {
					t.Fatal("missing import guard")
				}
				return run(cmd)
			}
			s.fail = func(action string) bool {
				if action == "restart" || deferred {
					s.running = false
					return true
				}
				return false
			}
			var want error
			if deferred {
				want = ErrTimezonePending
			} else if !rollback {
				want = ErrCronStopped
			}
			err := s.client.changeTimezone(t.Context(), to.Name, timezoneWriteOptions{importZone: from.Name, rollback: rollback})
			if !errors.Is(err, want) {
				t.Fatalf("rollback=%v deferred=%v got=%v want=%v", rollback, deferred, err, want)
			}
			s.fail = nil
			if err := s.client.RecoverTimezone(t.Context()); err != nil || !s.running || !s.enabled || state.zoneSetting != old || !state.Active {
				t.Fatal(err, state, s.cronState)
			}
		}
	}
}

func TestTimezoneRecoveryGuards(t *testing.T) {
	s, state, next := testZoneCron(t)
	c := s.client
	old := state.zoneSetting
	s.fail = func(action string) bool {
		if action == "restart" {
			s.running, s.enabled = false, false
			return true
		}
		return false
	}
	if err := c.SetTimezone(t.Context(), Revision(old), next.Name); !errors.Is(err, ErrCronStopped) || !s.running || !s.enabled || !slices.Equal(s.changes, []string{"restart", "enable", "start"}) {
		t.Fatal(err, s.cronState, s.changes)
	}
	// 未能安全读取恢复记录时, 保留该记录和全部系统设置.
	s.changes = nil
	if err := os.WriteFile(c.timezoneRecoveryPath, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.SetTimezone(t.Context(), Revision(old), next.Name); !errors.Is(err, ErrTimezonePending) || state.zoneSetting != old || len(s.changes) != 0 {
		t.Fatal(err, state, s.changes)
	}
}
