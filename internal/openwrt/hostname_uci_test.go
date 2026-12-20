package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// 用真实 ucode 写入临时 system 和内核文件, 在提交成功后模拟命令超时.
func TestHostnameSaveUCI(t *testing.T) {
	c, dir, path := isolatedHostnameUCI(t)
	ctx := t.Context()
	initial, err := c.Hostname(ctx)
	if err != nil || initial != (HostnameState{"imported", "imported"}) {
		t.Fatalf("initial: %+v %v", initial, err)
	}
	run := c.run
	writes := 0
	c.run = func(cmd *exec.Cmd) error {
		write := cmd.Args[2] == hostnameWriteCode
		if err := run(cmd); err != nil {
			t.Fatal(err)
		}
		if write {
			writes++
			if writes == 1 {
				checkHostname(t, path, initial.Hostname)
				return context.DeadlineExceeded
			}
		}
		return nil
	}
	for range 2 {
		if err := c.SetHostname(ctx, initial, "Office"); err != nil {
			t.Fatal(err)
		}
	}
	current, err := c.Hostname(ctx)
	if err != nil || current != (HostnameState{"Office", "Office"}) || writes != 2 {
		t.Fatalf("after retry: %+v %v writes=%d", current, err, writes)
	}
	if err := c.SetHostname(ctx, initial, "Stale"); !errors.Is(err, ErrHostnameChanged) {
		t.Fatalf("stale form: %v", err)
	}
	if err := os.WriteFile(dir+"/delta/system", []byte("system.device.hostname='staged'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.SetHostname(ctx, current, "New"); !errors.Is(err, ErrHostnamePending) {
		t.Fatalf("pending: %v", err)
	}
	checkHostname(t, path, "Office")
	config, err := os.ReadFile(dir + "/system")
	if err != nil || !strings.Contains(string(config), "hostname 'Office'") || !strings.Contains(string(config), "timezone 'GMT0'") {
		t.Fatalf("unexpected config: %s %v", config, err)
	}
}

func TestHostnameConditionalWriteUCI(t *testing.T) {
	c, dir, path := isolatedHostnameUCI(t)
	ctx := t.Context()
	initial, err := c.Hostname(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 两次回读之间由其它操作改名. 提交脚本本身也要比较两份原值.
	if err := os.WriteFile(path, []byte("External\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.changeHostname(ctx, initial, HostnameState{"imported", "Office"}); !errors.Is(err, ErrHostnameChanged) {
		t.Fatalf("concurrent kernel edit: %v", err)
	}
	checkHostname(t, path, "External")
	if err := os.WriteFile(dir+"/system", []byte("config system 'device'\n option timezone 'GMT0'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	before := HostnameState{Hostname: "External"}
	saved := HostnameState{"External", "Office"}
	if got, err := c.changeHostname(ctx, before, saved); err != nil || got != saved {
		t.Fatalf("unconfigured name: %+v %v", got, err)
	}
	if err := c.rollbackHostname(ctx, saved, before); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Hostname(ctx); err != nil || got != before {
		t.Fatalf("rollback: %+v %v", got, err)
	}
}
