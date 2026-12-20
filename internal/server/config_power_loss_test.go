package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type cutImportRouter struct {
	*fakeRouter
	path, cut string
}

// 模拟 OpenWrt 已提交的配置独立落盘, 在写入函数返回前结束进程, 跳过所有 defer.
func (r *cutImportRouter) written(step string, err error) error {
	if err != nil || step != r.cut {
		return err
	}
	data, err := json.Marshal(backupConfig{
		Hostname: r.hostname, Timezone: r.zone, Hosts: r.hosts, App: store.Config{RebootPlan: r.plan},
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(r.path, data, 0600); err != nil {
		return err
	}
	return syscall.Kill(os.Getpid(), syscall.SIGKILL)
}

func (r *cutImportRouter) ReplaceImportHosts(ctx context.Context, expected, next []openwrt.Host) error {
	return r.written("hosts", r.fakeRouter.ReplaceImportHosts(ctx, expected, next))
}

func (r *cutImportRouter) ReplaceImportHostname(ctx context.Context, expected, next openwrt.HostnameState, rollback bool) error {
	return r.written("hostname", r.fakeRouter.ReplaceImportHostname(ctx, expected, next, rollback))
}

func (r *cutImportRouter) ReplaceImportTimezone(ctx context.Context, expected, next string, rollback bool) error {
	return r.written("timezone", r.fakeRouter.ReplaceImportTimezone(ctx, expected, next, rollback))
}

func (r *cutImportRouter) ReplaceImportRebootPlan(ctx context.Context, expected, next store.RebootPlan, rollback bool) error {
	return r.written("cron", r.fakeRouter.ReplaceImportRebootPlan(ctx, expected, next, rollback))
}

func interruptConfigImport(t *testing.T, root, cut string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConfigImportPowerLoss$")
	cmd.Env = append(os.Environ(), "TMPDIR="+root, "CAPYBARA_TEST_IMPORT_ROOT="+root, "CAPYBARA_TEST_IMPORT_CUT="+cut)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected SIGKILL after %s: %v %s", cut, err, out)
	}
}

func TestConfigImportPowerLoss(t *testing.T) {
	before := backupConfig{
		Format: backupFormat, Version: backupVersion, Hostname: "before", Timezone: "UTC",
		Hosts: []openwrt.Host{{Name: "old.lan", IP: "192.168.1.1"}},
		App: store.Config{
			SessionTTLSeconds: 3600, Port: store.DefaultPort, RebootPlan: store.DefaultRebootPlan(),
			DeviceNotes: []store.DeviceNote{{MAC: "02:ab:cd:ef:12:34", Note: "原备注"}},
		},
	}
	boot := func(t *testing.T, root, cut string) (*api, *cutImportRouter) {
		t.Helper()
		path := filepath.Join(root, "system.json")
		var state backupConfig
		if cut == "" || cut == "recover" {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &state); err != nil {
				t.Fatal(err)
			}
		} else {
			state = before
		}
		r := &cutImportRouter{
			fakeRouter: &fakeRouter{hostname: state.Hostname, zone: state.Timezone, hosts: state.Hosts, plan: state.App.RebootPlan},
			path:       path, cut: cut,
		}
		if cut == "hostname" || cut == "timezone" {
			// 模拟 SSH 改动运行名称. 断电后原始运行名称只能从恢复记录取得.
			r.hostname, r.configuredHostname = "temporary", &state.Hostname
		}
		db := openDatabase(t, filepath.Join(root, "data", "capybara.db"))
		h := New(r, fstest.MapFS{}, db).(*api)
		// 用独立文件模拟 cron 可见的标记. 子进程突然退出后, 父进程可在服务启动前检查.
		h.runtime.PauseReboot = func(pause bool) error {
			marker := filepath.Join(root, "paused")
			if pause {
				return os.WriteFile(marker, nil, 0600)
			}
			if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		return h, r
	}
	if root := os.Getenv("CAPYBARA_TEST_IMPORT_ROOT"); root != "" {
		h, r := boot(t, root, os.Getenv("CAPYBARA_TEST_IMPORT_CUT"))
		if r.cut == "recover" {
			if !r.plan.Enabled || r.plan.Time != "03:00" {
				t.Fatalf("unexpected plan before recovery: %+v", r.plan)
			}
			r.cut = "timezone"
			h.AdoptSystemConfig(t.Context())
			t.Fatal("expected interruption during rollback")
		}
		if err := h.db.ImportConfig(t.Context(), before.App); err != nil {
			t.Fatal(err)
		}
		body := strings.NewReplacer(`"enabled":false`, `"enabled":true`, "04:00", "03:00").Replace(backupV1)
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		t.Fatalf("expected interruption during import, got HTTP %d", confirmedImport(t, h, c, body).Code)
	}
	for _, step := range []string{"hosts", "hostname", "timezone", "cron"} {
		t.Run(step, func(t *testing.T) {
			root := t.TempDir()
			checkPaused := func(want bool) {
				t.Helper()
				_, err := os.Stat(filepath.Join(root, "paused"))
				if want && err != nil || !want && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected cron pause %t after %s: %v", want, step, err)
				}
			}
			interruptConfigImport(t, root, step)
			checkPaused(step == "timezone" || step == "cron")
			if step == "cron" {
				// 系统已启用 03:00 重启计划. 回滚 cron 和时区后再次断电.
				interruptConfigImport(t, root, "recover")
				checkPaused(true)
			}
			h, r := boot(t, root, "")
			defer h.WaitForSetup()
			ctx := t.Context()
			if app, err := h.db.ExportConfig(ctx); err != nil || !reflect.DeepEqual(app, before.App) {
				t.Fatalf("unexpected application settings before recovery: %+v, err=%v", app, err)
			}
			if pending, err := h.db.PendingConfigImport(ctx); err != nil || pending == nil {
				t.Fatalf("missing pending import: %v", err)
			}
			wantLive := before.Hostname
			if step == "hostname" || step == "timezone" {
				wantLive = "temporary"
			}
			if step == "timezone" {
				// 时区暂时无法重载时先恢复其他独立项, 将原来的运行名称留到重载完成后还原.
				r.zoneErr = errors.New("system is busy")
				h.AdoptSystemConfig(ctx)
				checkPaused(true)
				if r.hostname != "Office-Router" || !reflect.DeepEqual(r.hosts, before.Hosts) {
					t.Fatalf("out-of-order rollback: names=%+v hosts=%v", r.hostnameState(), r.hosts)
				}
				r.zoneErr = nil
			}
			for range 2 {
				h.AdoptSystemConfig(ctx)
				checkPaused(false)
				if got, err := h.snapshot(ctx, r.zone); err != nil || !reflect.DeepEqual(got.backupConfig, before) || got.names.Hostname != wantLive {
					t.Fatalf("config after recovery: %+v, err=%v", got, err)
				}
				if pending, err := h.db.PendingConfigImport(ctx); err != nil || pending != nil {
					t.Fatalf("pending import after recovery: %v", err)
				}
			}
		})
	}
}
