package openwrt

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// 保存已部署的完整脚本, 用于验证历史摘要和回滚后原程序的逐字节检查.
//
//go:embed testdata/access-v1.sh
var accessHookV1 string

//go:embed testdata/access-v2.sh
var accessHookV2 string

//go:embed testdata/access-v3.sh
var accessHookV3 string

type accessUpgradeFixture struct {
	*Client
	root, hook        string
	rules             string
	previews, reloads int
	failure           string
}

func newAccessUpgrade(t *testing.T, hook string) *accessUpgradeFixture {
	t.Helper()
	f := &accessUpgradeFixture{Client: NewForListener(":8080"), root: t.TempDir(), rules: `drop comment "cb-deny"`}
	if hook == accessHookV2 {
		f.rules = `drop comment "cb-deny-v2"`
	} else if hook == accessHookV3 {
		f.rules = `drop comment "cb-deny-v3"`
	}
	f.hook = filepath.Join(f.root, accessHookPath)
	files := accessFiles(f.managementPorts)
	files[accessHookPath] = hook
	for name, content := range files {
		if err := installManagedFile(filepath.Join(f.root, name), content); err != nil {
			t.Fatal(err)
		}
	}
	f.run = func(cmd *exec.Cmd) error {
		switch cmd.Path {
		case "/usr/bin/ucode":
			switch cmd.Args[2] {
			case accessIncludeCode:
				var req accessRequest
				if json.NewDecoder(cmd.Stdin).Decode(&req) != nil || req.Ports != f.managementPorts {
					t.Fatal("invalid include request")
				}
				if f.failure == "registration" {
					return errUnavailable
				}
				io.WriteString(cmd.Stdout, "{}")
			case accessPreflight:
				f.previews++
				if f.failure != "preview" {
					io.WriteString(cmd.Stdout, "true")
				}
			default:
				t.Fatal("unexpected ucode script")
			}
		case "/sbin/fw4":
			if cmd.Args[1] == "check" {
				if f.failure == "check" {
					return errUnavailable
				}
				return nil
			}
			f.reloads++
			if f.failure == "reload" && f.reloads == 1 {
				return errUnavailable
			}
			data, err := os.ReadFile(f.hook)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) == accessHook && f.failure != "stale" {
				f.rules = accessDeny
			}
		case "/usr/sbin/nft":
			if cmd.Args[len(cmd.Args)-1] == "input" {
				if f.rules == accessDeny {
					io.WriteString(cmd.Stdout, sshEntry+"\n")
				}
				io.WriteString(cmd.Stdout, accessInput(f.managementPorts))
			} else {
				io.WriteString(cmd.Stdout, "accept comment \"cb-wired\"\n"+f.rules)
			}
		default:
			t.Fatal(cmd.Path)
		}
		return nil
	}
	return f
}

func (f *accessUpgradeFixture) expectHook(t *testing.T, expected string) {
	t.Helper()
	if data, err := os.ReadFile(f.hook); err != nil || string(data) != expected {
		t.Fatal("unexpected management hook", err)
	}
}

func testLegacyHooks(t *testing.T, check func(*testing.T, string)) {
	t.Helper()
	for version, hook := range map[string]string{"v1": accessHookV1, "v2": accessHookV2, "v3": accessHookV3} {
		t.Run(version, func(t *testing.T) { check(t, hook) })
	}
}

func TestAccessHookUpgrade(t *testing.T) {
	testLegacyHooks(t, testAccessHookUpgrade)
}

func testAccessHookUpgrade(t *testing.T, hook string) {
	f := newAccessUpgrade(t, hook)
	// 在激活前反复中断, 旧版仍能读取原脚本和运行中的规则.
	for _, fail := range []string{"registration", "preview", "", ""} {
		f.failure = fail
		err := f.checkManagementUpgrade(t.Context(), f.root)
		if (err == nil) != (fail == "") || f.reloads != 0 || f.rules == accessDeny {
			t.Fatalf("failed trial %q: %v", fail, err)
		}
		f.expectHook(t, hook)
	}
	if f.previews != 3 {
		t.Fatal("missing preflight")
	}
	for range 2 {
		if err := f.ensureManagementAccess(t.Context(), f.root); err != nil || f.reloads != 1 || f.rules != accessDeny {
			t.Fatal("failed upgrade", err)
		}
		f.expectHook(t, accessHook)
	}
	if err := f.checkManagementUpgrade(t.Context(), f.root); err != nil {
		t.Fatal("future upgrade", err)
	}
}

func TestAccessHookUpgradeRollback(t *testing.T) {
	testLegacyHooks(t, testAccessHookUpgradeRollback)
}

func testAccessHookUpgradeRollback(t *testing.T, hook string) {
	for _, failure := range []string{"registration", "check", "reload", "stale"} {
		t.Run(failure, func(t *testing.T) {
			f := newAccessUpgrade(t, hook)
			f.failure = failure
			if !errors.Is(f.ensureManagementAccess(t.Context(), f.root), ErrManagementAccess) || f.rules == accessDeny {
				t.Fatal("expected rollback")
			}
			f.expectHook(t, hook)
			f.failure = ""
			if err := f.ensureManagementAccess(t.Context(), f.root); err != nil || f.rules != accessDeny {
				t.Fatal("failed retry", err)
			}
		})
	}
}

func TestAccessHookUpgradeInterruption(t *testing.T) {
	testLegacyHooks(t, testAccessHookUpgradeInterruption)
}

func testAccessHookUpgradeInterruption(t *testing.T, hook string) {
	f := newAccessUpgrade(t, hook)
	change := accessChanges{root: f.root, files: accessFiles(f.managementPorts)}
	if err := change.install(); err != nil {
		t.Fatal(err)
	}
	// 文件切换已完成但尚未重载, 运行标记仍来自旧版.
	f.expectHook(t, accessHook)
	if err := f.ensureManagementAccess(t.Context(), f.root); err != nil || f.reloads != 1 || f.rules != accessDeny {
		t.Fatal("stale active hook", err)
	}
	custom := hook + "# local edit\n"
	if err := os.WriteFile(f.hook, []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	change.undo()
	f.expectHook(t, custom)
	if !errors.Is(f.ensureManagementAccess(t.Context(), f.root), ErrManagementAccess) || f.reloads != 1 {
		t.Fatal("accepted modified hook")
	}
	f.expectHook(t, custom)
}
