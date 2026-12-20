package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// 先让命令真正写入, 再模拟成功回执丢失. OpenWrt 上同时使用隔离 UCI 和真实规则生成器.
func TestLimitLostReplies(t *testing.T) {
	first := DeviceLimit{MAC: limitedMAC, Download: 10000}
	modify := DeviceLimit{MAC: limitedMAC, Upload: 123, Download: 20000}
	for _, step := range []string{"register", "first", "modify", "nft", "clear", "unregister"} {
		t.Run(step, func(t *testing.T) {
			s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}}
			c := s.client(t)
			if _, err := exec.LookPath("ucode"); err == nil {
				c, _ = powerLimitClient(t, "", "")
			}
			expected := DeviceLimit{MAC: limitedMAC}
			target, script := first, limitsWriteCode
			switch step {
			case "modify", "clear", "unregister":
				if err := c.SetDeviceLimit(t.Context(), expected, first); err != nil {
					t.Fatal(err)
				}
				expected = first
				target = modify
				if step != "modify" {
					target = DeviceLimit{MAC: limitedMAC}
				}
			}
			if step == "register" || step == "unregister" {
				script = limitIncludeCode
			}
			run, dropped := c.run, false
			c.run = func(cmd *exec.Cmd) error {
				match := cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == script
				if step == "nft" {
					match = cmd.Path == "/usr/sbin/nft" && cmd.Args[1] == "-f"
				}
				if err := run(cmd); err != nil {
					return err
				}
				if match && !dropped {
					dropped = true
					return context.DeadlineExceeded
				}
				return nil
			}
			if err := c.SetDeviceLimit(t.Context(), expected, target); err != nil || !dropped {
				t.Fatalf("save: %v, dropped=%t", err, dropped)
			}
			status, err := c.DeviceLimits(t.Context())
			var want []DeviceLimit
			if target.Download > 0 {
				want = []DeviceLimit{target}
			}
			if err != nil || !status.Active || !slices.Equal(status.Limits, want) || c.hasLimitHooks() != (len(want) > 0) {
				t.Fatalf("unexpected state: %+v, %v", status, err)
			}
		})
	}
}

func TestLimitUncertainWrite(t *testing.T) {
	for _, step := range []string{"before-commit", "after-commit", "external", "nft", "rollback", "registration"} {
		t.Run(step, func(t *testing.T) {
			s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}}
			if step == "rollback" {
				s.fail = "apply"
			}
			if step == "before-commit" {
				s.rows = []DeviceLimit{}
			}
			c := s.client(t)
			run := c.run
			block := false
			target := DeviceLimit{MAC: limitedMAC, Upload: 100}
			other := DeviceLimit{MAC: "02:00:00:00:00:02", Upload: 300}
			c.run = func(cmd *exec.Cmd) error {
				if block {
					return context.DeadlineExceeded
				}
				if step == "before-commit" && cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == limitsWriteCode {
					block = true
					return context.DeadlineExceeded
				}
				if err := run(cmd); err != nil {
					return err
				}
				switch step {
				case "registration":
					block = s.include
				case "after-commit":
					block = s.writes == 1
				case "nft":
					block = s.apply == 1
				case "rollback":
					block = s.writes == 2
				case "external":
					if s.writes == 1 {
						s.rows = []DeviceLimit{other}
						return context.DeadlineExceeded
					}
				}
				if block {
					return context.DeadlineExceeded
				}
				return nil
			}
			if err := c.SetDeviceLimit(t.Context(), DeviceLimit{MAC: limitedMAC}, target); !errors.Is(err, ErrLimitPending) || !s.include || !c.hasLimitHooks() {
				t.Fatalf("unconfirmed result: %v, include=%t, hooks=%t", err, s.include, c.hasLimitHooks())
			}
			c.run = run
			// 恢复只同步已经保存的值. 即使随后收到第二次恢复请求也保持原有计数器.
			writes := s.writes
			var want []DeviceLimit
			switch step {
			case "after-commit", "nft":
				want = []DeviceLimit{target}
			case "external":
				want = []DeviceLimit{other}
			}
			for range 2 {
				if err := c.RefreshDeviceLimits(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			got, err := c.DeviceLimits(t.Context())
			if err != nil || s.writes != writes || !got.Active || !slices.Equal(got.Limits, want) ||
				c.hasLimitHooks() != (len(want) > 0) || s.include != (len(want) > 0) {
				t.Fatalf("recovery: %+v, writes=%d, err=%v", got, s.writes, err)
			}
			if step == "nft" && s.apply != 1 {
				t.Fatal("reapplied confirmed table")
			}
		})
	}
}

func TestLimitSyncBeforeCleanup(t *testing.T) {
	for _, pkg := range []string{"capybara", "firewall"} {
		t.Run(pkg, func(t *testing.T) {
			s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}}
			c := s.client(t)
			ctx := t.Context()
			clear := DeviceLimit{MAC: limitedMAC}
			initial := DeviceLimit{MAC: limitedMAC, Upload: 200}
			if err := c.SetDeviceLimit(ctx, clear, initial); err != nil {
				t.Fatal(err)
			}
			// 只让正式文件的同步失败. 即使 UCI 已经清空, 防火墙也已经注销, 仍须保留入口.
			path := filepath.Join(c.limitRoot, "etc/config", pkg)
			if err := os.Chmod(path, 0666); err != nil {
				t.Fatal(err)
			}
			err := c.SetDeviceLimit(ctx, initial, clear)
			if !errors.Is(err, ErrLimitPending) || !c.hasLimitHooks() || s.include != (pkg == "capybara") {
				t.Fatalf("uncertain removal: include=%t, err=%v", s.include, err)
			}
			if err := c.RefreshDeviceLimits(ctx); !errors.Is(err, ErrLimitPending) || !c.hasLimitHooks() {
				t.Fatalf("retry skipped sync: %v", err)
			}
			// 配置已经清空但内核仍执行旧规则时, 查询应显示结果尚未生效.
			if got, err := c.DeviceLimits(ctx); err != nil || len(got.Limits) != 0 || got.Active != (pkg == "firewall") {
				t.Fatalf("status=%+v err=%v", got, err)
			}
			if err := os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			if err := c.RefreshDeviceLimits(ctx); err != nil || s.include || s.table != "" || c.hasLimitHooks() {
				t.Fatalf("cleanup after sync: %v", err)
			}
		})
	}
}

func TestLimitPartialCleanup(t *testing.T) {
	for _, remain := range []string{"fw4", LimitHookPath, LimitKeepPath} {
		t.Run(remain, func(t *testing.T) {
			s := mockLimitSystem{include: remain == "fw4"}
			c := s.client(t)
			if remain != "fw4" {
				body := limitHook
				if remain == LimitKeepPath {
					body = limitKeep
				}
				if err := installManagedFile(filepath.Join(c.limitRoot, remain), body); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.RefreshDeviceLimits(t.Context()); err != nil || s.include {
				t.Fatalf("registration: %v", err)
			}
			for _, name := range []string{LimitHookPath, LimitKeepPath} {
				if _, err := os.Lstat(filepath.Join(c.limitRoot, name)); !os.IsNotExist(err) {
					t.Fatalf("left %s", name)
				}
			}
		})
	}
}
