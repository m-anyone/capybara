package openwrt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestReplaceImportHostname(t *testing.T) {
	imported := HostnameState{"Office", "Office"}
	before := HostnameState{"Live", "Old"}
	saved := HostnameState{"Live", "Office"}
	applied := HostnameState{"Office", "Old"}
	for _, tc := range []struct {
		name              string
		original, current HostnameState
		rollback          bool
		actions           []string
	}{
		{"replace both", before, before, false, []string{"commit", "apply"}},
		{"replace saved only", applied, applied, false, []string{"commit"}},
		{"replace live only", saved, saved, false, []string{"apply"}},
		{"retry after commit", before, saved, false, []string{"apply"}},
		{"retry after success", before, imported, false, nil},
		{"restore both", before, imported, true, []string{"commit", "apply"}},
		{"restore after commit", before, saved, true, []string{"commit"}},
		{"restore after UCI rollback", before, applied, true, []string{"apply"}},
		{"restore after reboot", before, HostnameState{"Old", "Old"}, true, []string{"apply"}},
		{"restore default after reboot", HostnameState{"live.test", ""}, HostnameState{"OpenWrt", ""}, true, []string{"apply"}},
		{"retry after rollback", before, before, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := tc.original, imported
			if tc.rollback {
				from, to = to, from
			}
			d := hostnameDevice{HostnameState: tc.current}
			err := d.client(t).replaceImportHostname(t.Context(), from, to, tc.rollback)
			if err != nil || d.HostnameState != to || !slices.Equal(d.actions, tc.actions) {
				t.Fatalf("replace: %v, current=%+v actions=%v", err, d.HostnameState, d.actions)
			}
		})
	}
}

func TestImportHostnameConflicts(t *testing.T) {
	before := HostnameState{"Live", "Old"}
	imported := HostnameState{"Office", "Office"}
	for _, rollback := range []bool{false, true} {
		from, to := before, imported
		if rollback {
			from, to = to, from
		}
		for _, state := range []HostnameState{{"Other", "Old"}, {"Office", "Other"}, {"Old", "Office"}} {
			d := hostnameDevice{HostnameState: state}
			err := d.client(t).replaceImportHostname(t.Context(), from, to, rollback)
			if !errors.Is(err, ErrImportConflict) || len(d.actions) > 0 {
				t.Fatalf("external edit %+v: %v, actions=%v", state, err, d.actions)
			}
		}
	}
	for _, bad := range []HostnameState{{"old.name", "old.name"}, {"Office", "Old"}, {"Office", ""}} {
		if err := testClient(t).ReplaceImportHostname(t.Context(), before, bad, false); !errors.Is(err, ErrInvalidHostname) {
			t.Fatalf("invalid import target %+v: %v", bad, err)
		}
	}
}

func TestImportHostnameInterruptedCommit(t *testing.T) {
	before := HostnameState{"Live", "Old"}
	imported := HostnameState{"Office", "Office"}
	for _, tc := range []struct {
		name          string
		written, want HostnameState
		wantErr       error
	}{
		{"commit failed", before, before, errUnavailable},
		{"commit succeeded", HostnameState{"Live", "Office"}, imported, nil},
		{"SSH edit", HostnameState{"SSH", "Office"}, HostnameState{"SSH", "Office"}, ErrImportConflict},
		{"LuCI edit", HostnameState{"Live", "Other"}, HostnameState{"Live", "Other"}, ErrImportConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := hostnameDevice{HostnameState: before}
			d.onWrite = func(action string, next HostnameState) error {
				if action == "commit" {
					d.HostnameState = tc.written
					return context.DeadlineExceeded
				}
				return nil
			}
			err := d.client(t).replaceImportHostname(t.Context(), before, imported, false)
			if !errors.Is(err, tc.wantErr) || d.HostnameState != tc.want {
				t.Fatalf("interrupted commit: %v, current=%+v", err, d.HostnameState)
			}
		})
	}
}

// 在 OpenWrt 上运行正式脚本, 将 UCI 正式配置, 暂存区和内核设备名都指向临时目录.
func isolatedHostnameUCI(t *testing.T) (*Client, string, string) {
	t.Helper()
	binary, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	dir := t.TempDir()
	for _, name := range []string{"delta", "overlay"} {
		if err := os.Mkdir(dir+"/"+name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := hostnameFile(t, "imported")
	config := dir + "/system"
	if err := os.WriteFile(config, []byte("config system 'device'\n option hostname 'imported'\n option timezone 'GMT0'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cursor := fmt.Sprintf("cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay")
	isolate := strings.NewReplacer("cursor()", cursor, "/etc/config/", dir+"/", "/proc/sys/kernel/hostname", path)
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		script := isolate.Replace(cmd.Args[2])
		if strings.Contains(script, "cursor()") || strings.Contains(script, "/etc/") || strings.Contains(script, "/proc/") {
			t.Fatal("expected isolated UCI")
		}
		cmd.Path, cmd.Args[2], cmd.Stderr = binary, script, os.Stderr
		return cmd.Run()
	}
	return c, dir, path
}

func TestReplaceImportHostnameUCI(t *testing.T) {
	c, dir, path := isolatedHostnameUCI(t)
	ctx := t.Context()
	config := dir + "/system"
	replace := func(expected, next HostnameState, rollback bool, want error) {
		t.Helper()
		if err := c.replaceImportHostname(ctx, expected, next, rollback); !errors.Is(err, want) {
			t.Fatalf("replace %+v with %+v: %v, want %v", expected, next, err, want)
		}
		if want == nil {
			if got, err := c.Hostname(ctx); err != nil || got != next {
				t.Fatalf("after replace: %+v, %v, want %+v", got, err, next)
			}
		}
	}
	imported := HostnameState{"imported", "imported"}
	original := HostnameState{"original", "original"}
	split := HostnameState{"imported", "original"}
	missing := HostnameState{"live.test", ""}
	replace(imported, missing, true, nil)
	replace(missing, imported, false, nil)
	replace(imported, split, true, nil)
	replace(split, imported, false, nil)
	replace(imported, original, false, nil)
	replace(imported, original, false, nil)
	checkHostname(t, path, "original")
	// 磁盘的第三种值优先, 即使内核仍显示导入的设备名.
	if err := os.WriteFile(path, []byte("imported\n"), 0600); err != nil {
		t.Fatal(err)
	}
	replace(imported, HostnameState{"other", "other"}, false, ErrImportConflict)
	checkHostname(t, path, "imported")
	// 时区处理会调用 system reload. 设备名不一致时先等管理员完成修改.
	zones := [2]zoneSetting{{"", "GMT0"}, {"Asia/Shanghai", "CST-8"}}
	if err := c.runUCIScript(ctx, zoneImportWriteCode, zones, nil); !errors.Is(err, errUnavailable) {
		t.Fatalf("timezone update pending hostname edit: %v", err)
	}
	replace(split, original, false, nil)
	if err := c.runUCIScript(ctx, zoneImportWriteCode, zones, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/delta/system", []byte("system.device.hostname='staged'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	replace(original, imported, false, ErrHostnamePending)
	replace(imported, original, true, nil)
	data, err := os.ReadFile(config)
	if err != nil || !strings.Contains(string(data), "hostname 'original'") || !strings.Contains(string(data), "timezone 'CST-8'") {
		t.Fatalf("saved configuration: %s (%v)", data, err)
	}
}
