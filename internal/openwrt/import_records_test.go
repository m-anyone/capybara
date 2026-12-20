package openwrt

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"capybara/internal/store"
)

func TestReplaceImportHosts(t *testing.T) {
	ctx := t.Context()
	original := []Host{{Name: "old.home", IP: "192.0.2.1"}}
	imported := []Host{{Name: "new.home", IP: "192.0.2.2"}}
	current := []Host{{Name: "external.home", IP: "192.0.2.3"}}
	writes, reloads := 0, 0
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/etc/init.d/dnsmasq" {
			switch cmd.Args[1] {
			case "reload":
				reloads++
			case "running":
			default:
				t.Fatal("unexpected dnsmasq command")
			}
			return nil
		}
		switch cmd.Args[2] {
		case hostsCheckedReadCode:
			return json.NewEncoder(cmd.Stdout).Encode(current)
		case hostsWriteCode:
			var data hostsUpdate
			if json.NewDecoder(cmd.Stdin).Decode(&data) != nil || !slices.Equal(data.Previous, current) {
				t.Fatal("missing host comparison")
			}
			writes++
			current = data.Next
			_, err := io.WriteString(cmd.Stdout, "ok")
			return err
		}
		t.Fatal("unexpected command")
		return nil
	}
	restore := hostWriteOptions{importExpected: &imported}
	if err := c.setHosts(ctx, original, restore); !errors.Is(err, ErrImportConflict) || writes != 0 || reloads != 0 {
		t.Fatalf("changed external DNS records: %v", err)
	}
	current = imported
	for range 2 {
		if err := c.setHosts(ctx, original, restore); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(current, original) || writes != 1 || reloads != 2 {
		t.Fatalf("resumed DNS recovery: %v, writes=%d, reloads=%d", current, writes, reloads)
	}
}

func TestReplaceImportRebootPlan(t *testing.T) {
	ctx := t.Context()
	s := newTestCron(t)
	s.enabled, s.running = true, true
	original := store.DefaultRebootPlan()
	imported := store.RebootPlan{Enabled: true, Time: "03:00", Days: []int{7, 1}}
	other := imported
	other.Time = "03:30"
	const extra = "5 0 * * * /usr/bin/example\n"
	write := func(plan store.RebootPlan) {
		t.Helper()
		if err := os.WriteFile(s.path, []byte(extra+cronBlock(plan)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(other)
	restore := cronWriteOptions{importExpected: &imported, rollback: true}
	if err := s.savePlan(ctx, original, restore); !errors.Is(err, ErrImportConflict) || len(s.changes) != 0 {
		t.Fatalf("overwrote external plan: %v", err)
	}
	write(imported)
	for range 2 {
		if err := s.savePlan(ctx, original, restore); err != nil {
			t.Fatal(err)
		}
	}
	file, section, err := s.load()
	if err != nil || !strings.HasPrefix(file.body, extra) || !section.plan.Equal(original) ||
		!slices.Equal(s.changes, []string{"reload", "reload"}) {
		t.Fatalf("resumed cron recovery: %v, %v, %v", section.plan, s.changes, err)
	}
	// 原来已有启用的条目, 管理员停用了 cron. 还原条目后保持该服务状态.
	s.running, s.enabled, s.changes = false, false, nil
	if err := s.savePlan(ctx, imported, cronWriteOptions{importExpected: &original, rollback: true}); err != nil {
		t.Fatal(err)
	}
	_, section, err = s.load()
	if err != nil || !section.plan.Equal(imported) || s.running || s.enabled || len(s.changes) != 0 {
		t.Fatalf("restoring a paused schedule changed cron: %v, %v", s.changes, err)
	}
}

func TestImportCronConcurrentEdit(t *testing.T) {
	s := newTestCron(t)
	imported := store.RebootPlan{Enabled: true, Time: "03:00", Days: []int{1}}
	if err := os.WriteFile(s.path, []byte(cronBlock(imported)), 0600); err != nil {
		t.Fatal(err)
	}
	// 模拟管理员在读取任务表后添加另一条任务.
	run := s.client.run
	s.client.run = func(cmd *exec.Cmd) error {
		if cmd.Args[1] == "enabled" {
			if err := os.WriteFile(s.path, []byte(cronBlock(imported)+"# other\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return run(cmd)
	}
	restore := cronWriteOptions{importExpected: &imported, rollback: true}
	if err := s.savePlan(t.Context(), store.DefaultRebootPlan(), restore); !errors.Is(err, ErrCronConflict) {
		t.Fatalf("expected retryable file conflict: %v", err)
	}
	s.client.run = run
	if err := s.savePlan(t.Context(), store.DefaultRebootPlan(), restore); err != nil {
		t.Fatal(err)
	}
	file, section, err := s.load()
	if err != nil || section.plan.Enabled || !strings.Contains(file.body, "# other") {
		t.Fatalf("lost unrelated cron change: %v", err)
	}
}
