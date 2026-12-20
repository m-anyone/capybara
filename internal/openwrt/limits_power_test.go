package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// UCI 和系统钩子落在同一临时根目录. 子进程在指定写入点退出, 启动时以已提交的 UCI 为准.
func TestDeviceLimitPowerLoss(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	first := DeviceLimit{MAC: limitedMAC, Upload: 200, Download: 700}
	changed := DeviceLimit{MAC: limitedMAC, Download: 1500}
	clear := DeviceLimit{MAC: limitedMAC}
	if root := os.Getenv("CAPYBARA_TEST_LIMIT_ROOT"); root != "" {
		c, _ := powerLimitClient(t, root, os.Getenv("CAPYBARA_TEST_LIMIT_CUT"))
		switch os.Getenv("CAPYBARA_TEST_LIMIT_ACTION") {
		case "first":
			t.Fatal(c.SetDeviceLimit(t.Context(), clear, first))
		case "modify":
			t.Fatal(c.SetDeviceLimit(t.Context(), first, changed))
		case "clear":
			t.Fatal(c.SetDeviceLimit(t.Context(), first, clear))
		case "recover":
			t.Fatal(c.RefreshDeviceLimits(t.Context()))
		}
		t.Fatal("unknown interruption scenario")
	}
	for _, tc := range []struct {
		action, at string
		want       DeviceLimit
	}{
		{"first", "before-include", clear}, {"first", "include", clear},
		{"first", "uci", first}, {"first", "nft", first},
		{"modify", "before-uci", first}, {"modify", "uci", changed}, {"modify", "nft", changed},
		{"clear", "before-uci", first}, {"clear", "uci", clear}, {"clear", "nft", clear}, {"clear", "include", clear},
	} {
		t.Run(tc.action+"/"+tc.at, func(t *testing.T) {
			c, _ := powerLimitClient(t, "", "")
			if tc.action != "first" {
				if err := c.SetDeviceLimit(t.Context(), clear, first); err != nil {
					t.Fatal(err)
				}
			}
			root := c.limitRoot
			cutLimitProcess(t, root, tc.action, tc.at)
			switch {
			case tc.action == "first" && tc.at == "nft":
				// 整机断电时内核表丢失. 其它场景保留模拟表, 覆盖服务中断后的旧规则清理.
				if err := os.WriteFile(root+"/table", nil, 0600); err != nil {
					t.Fatal(err)
				}
			case tc.action == "modify" && tc.at == "uci":
				cutLimitProcess(t, root, "recover", "nft")
			case tc.action == "clear" && tc.at == "uci":
				cutLimitProcess(t, root, "recover", "include")
			}
			for i := range 2 {
				boot, s := powerLimitClient(t, root, "")
				if err := boot.RefreshDeviceLimits(t.Context()); err != nil {
					t.Fatal(err)
				}
				checkRecoveredLimits(t, boot, s, tc.want)
				if i > 0 && s.apply != 0 {
					t.Fatal("reloading unchanged limits reset the live table")
				}
			}
		})
	}
}

func cutLimitProcess(t *testing.T, root, action, at string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDeviceLimitPowerLoss$")
	cmd.Env = append(os.Environ(), "TMPDIR="+root, "CAPYBARA_TEST_LIMIT_ROOT="+root, "CAPYBARA_TEST_LIMIT_ACTION="+action, "CAPYBARA_TEST_LIMIT_CUT="+at)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected interruption at %s/%s: %v %s", action, at, err, out)
	}
}

func checkRecoveredLimits(t *testing.T, c *Client, s *mockLimitSystem, want DeviceLimit) {
	t.Helper()
	active := want.Upload != 0 || want.Download != 0
	var rows []DeviceLimit
	if active {
		rows = []DeviceLimit{want}
	}
	status, err := c.DeviceLimits(t.Context())
	if err != nil || !status.Active || !slices.Equal(status.Limits, rows) {
		t.Fatalf("recovered UCI: %+v %v", status, err)
	}
	rules, err := c.makeLimitRules(t.Context(), rows, []string{"br-lan"})
	if err != nil || s.table != strings.TrimPrefix(rules.Script, "destroy table "+limitTable+"\n") {
		t.Fatalf("unexpected running rules: %s %v", s.table, err)
	}
	for _, name := range []string{LimitKeepPath, LimitHookPath} {
		path := filepath.Join(c.limitRoot, name)
		if active {
			if !trustedLimitFile(path, name) {
				t.Fatalf("missing managed file %s", name)
			}
		} else if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected leftover %s", name)
		}
	}
	fw, err := os.ReadFile(c.limitRoot + "/etc/config/firewall")
	if err != nil || !strings.Contains(string(fw), "outside") || strings.Contains(string(fw), LimitHookPath) != active || strings.Contains(string(fw), "capybara_limits") != active {
		t.Fatalf("unexpected fw4 registration: %s %v", fw, err)
	}
}

func powerLimitClient(t *testing.T, root, cut string) (*Client, *mockLimitSystem) {
	t.Helper()
	s := new(mockLimitSystem)
	c := s.client(t)
	if root == "" {
		// 首次保存时使用真实的空环境, 由限速代码创建专用 UCI 文件.
		root = t.TempDir()
		for _, sub := range []string{"var/run", "etc/config", "delta", "overlay"} {
			if err := os.MkdirAll(filepath.Join(root, sub), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(root+"/etc/config/firewall", []byte("config zone 'outside'\n option name 'wan'\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" {
		t.Fatal("expected isolated test root")
	}
	c.limitRoot = root
	if table, err := os.ReadFile(root + "/table"); err == nil {
		s.table = string(table)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	c.stat = func(path string) (os.FileInfo, error) {
		if path != LimitConfigPath {
			t.Fatalf("unexpected stat: %s", path)
		}
		return os.Stat(filepath.Join(root, path))
	}
	interrupt := func(at string) {
		if cut == at {
			t.Fatal(syscall.Kill(os.Getpid(), syscall.SIGKILL))
		}
	}
	// 仅让真实 ucode 执行配置读写和规则生成. nft 与网桥状态由替身提供.
	mock := c.run
	cursor := fmt.Sprintf("cursor(%q,%q,%q)", root+"/etc/config", root+"/delta", root+"/overlay")
	replace := strings.NewReplacer("/etc/config/", root+"/etc/config/", "cursor()", cursor)
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/sbin/nft" {
			if err := mock(cmd); err != nil {
				return err
			}
			if slices.Equal(cmd.Args[1:], []string{"-f", "-"}) {
				if err := os.WriteFile(root+"/table", []byte(s.table), 0600); err != nil {
					t.Fatal(err)
				}
				interrupt("nft")
			}
			return nil
		}
		if cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 || cmd.Args[1] != "-e" {
			t.Fatalf("unexpected executable %s", cmd.Path)
		}
		var at string
		switch cmd.Args[2] {
		case limitNetworkCode:
			var registered bool
			if err := c.runUCIScript(t.Context(), limitRegisteredCode, nil, &registered); err != nil {
				return err
			}
			return json.NewEncoder(cmd.Stdout).Encode(limitNetwork{Devices: []string{"br-lan"}, Registered: registered})
		case limitIncludeCode:
			at = "include"
		case limitsWriteCode:
			at = "uci"
		case limitsReadCode, limitBuildCode, limitRegisteredCode:
		default:
			t.Fatal("unexpected ucode script")
		}
		body := replace.Replace(cmd.Args[2])
		if strings.Contains(body, `"/etc/config/`) || strings.Contains(body, "cursor()") || strings.Contains(body, `require("ubus")`) {
			t.Fatal("unisolated UCI command")
		}
		if at != "" {
			interrupt("before-" + at)
		}
		cmd.Args[2], cmd.Stderr = body, os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
		if at != "" {
			interrupt(at)
		}
		return nil
	}
	return c, s
}
