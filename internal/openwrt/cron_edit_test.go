package openwrt

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"capybara/internal/store"
)

func TestCronEditAfterPause(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	on := store.DefaultRebootPlan()
	on.Enabled = true
	if err := s.edit(ctx, store.DefaultRebootPlan(), on); err != nil {
		t.Fatal(err)
	}
	off := on
	off.Enabled = false
	if err := s.edit(ctx, on, off); err != nil {
		t.Fatal(err)
	}
	// 手机已暂停计划, 电脑仍提交打开页面时的启用状态.
	s.changes = nil
	draft := on
	draft.Time = "03:00"
	if err := s.edit(ctx, on, draft); !errors.Is(err, ErrRebootPlanChanged) {
		t.Fatal("stale edit", err)
	}
	if got, err := s.read(ctx); err != nil || !got.Equal(off) || len(s.changes) != 0 {
		t.Fatal("stale edit touched paused plan", got, s.changes, err)
	}
	// 用户核对停用状态后再次提交, 丢失响应后的同一次重试也只重载一次.
	for range 2 {
		if err := s.edit(ctx, off, draft); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.read(ctx); err != nil || !got.Equal(draft) || !slices.Equal(s.changes, []string{"reload"}) {
		t.Fatal("retry", got, s.changes, err)
	}
}

func TestCronEditSameTarget(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.running, s.enabled = true, true
	plan := store.RebootPlan{Enabled: true, Time: "23:09", Days: []int{3, 7}}
	// 相同日期允许不同顺序. 使用非标准空白, 验证提交和修复保留原始字节.
	body := "# other task\n" + strings.Replace(cronBlock(plan), "9 23 * * 3,0", "09\t23 * * 0,3", 1)
	if err := os.WriteFile(s.path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.edit(ctx, store.DefaultRebootPlan(), plan); err != nil || len(s.changes) != 0 {
		t.Fatal("same target", err, s.changes)
	}
	s.running, s.enabled = false, false
	if err := s.edit(ctx, plan, plan); err != nil || !slices.Equal(s.changes, []string{"enable", "start"}) {
		t.Fatal("repair", err, s.changes)
	}
	if got, err := os.ReadFile(s.path); err != nil || string(got) != body {
		t.Fatal("rewrote equivalent schedule", string(got), err)
	}
}

func TestCronEditFileRace(t *testing.T) {
	ctx := t.Context()
	before := store.DefaultRebootPlan()
	next := before
	next.Enabled = true
	other := before
	other.Days = []int{3}
	for _, tc := range []struct {
		body string
		want error
	}{
		{cronBlock(other), ErrRebootPlanChanged},
		{cronBegin + "\n", ErrCronConflict},
		{"# unrelated edit\n", ErrCronConflict},
	} {
		s := newTestCron(t)
		run := s.client.run
		s.client.run = func(cmd *exec.Cmd) error {
			// 首次加载后, 管理员在替换前写入了新任务表.
			if cmd.Args[1] == "enabled" {
				if err := os.WriteFile(s.path, []byte(tc.body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			return run(cmd)
		}
		if err := s.edit(ctx, before, next); !errors.Is(err, tc.want) {
			t.Fatalf("race: %v, want %v", err, tc.want)
		}
		if got, err := os.ReadFile(s.path); err != nil || string(got) != tc.body || len(s.changes) != 0 {
			t.Fatal("overwrote concurrent change", string(got), s.changes, err)
		}
	}
}
