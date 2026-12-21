package openwrt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/layout"
)

func hookLayout(t *testing.T, root string) {
	t.Helper()
	for _, dir := range []string{layout.Dir, filepath.Dir(layout.Bin)} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, layout.Program), filepath.Join(root, layout.Bin)); err != nil {
		t.Fatal(err)
	}
}

func checkSystemHooks(t *testing.T, root string) {
	t.Helper()
	for _, list := range [][]string{AccessAssetPaths, {LimitHookPath, LimitKeepPath}} {
		manifest, err := os.ReadFile(filepath.Join(root, list[len(list)-1]))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range list {
			target := filepath.Join(hookDir, filepath.Base(name))
			if !layout.TrustedLink(filepath.Join(root, name), filepath.Join(root, target)) {
				t.Fatal("incorrect system link", name)
			}
			if !strings.Contains(string(manifest), name+"\n") || !strings.Contains(string(manifest), target+"\n") {
				t.Fatal("incomplete backup", name, string(manifest))
			}
			if info, err := os.Lstat(filepath.Join(root, target)); err != nil || !info.Mode().IsRegular() {
				t.Fatal(name, err)
			}
		}
	}
}

func TestServiceHooksLifecycle(t *testing.T) {
	s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}}
	c := s.client(t)
	root := c.limitRoot
	hookLayout(t, root)
	if err := migrateServiceHooks(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, hookDir)); !os.IsNotExist(err) {
		t.Fatal("created unused files", err)
	}
	a := accessChanges{root: root, files: accessFiles("80 443 8080")}
	if err := a.install(); err != nil {
		t.Fatal(err)
	}
	undo, err := c.ensureLimitHooks(t.Context())
	if err != nil || !c.hasLimitHooks() {
		t.Fatal(err)
	}
	checkSystemHooks(t, root)
	change := accessChanges{root: root, files: accessFiles("80 443 9000")}
	if err := change.install(); err != nil {
		t.Fatal(err)
	}
	if data, err := a.read(accessInputPath); err != nil || data != accessInput("80 443 9000") {
		t.Fatal("port update", data, err)
	}
	change.undo()
	if data, err := a.read(accessInputPath); err != nil || data != accessInput("80 443 8080") {
		t.Fatal("port rollback", data, err)
	}
	checkSystemHooks(t, root)
	if err := undo(); err != nil || c.hasLimitHooks() {
		t.Fatal("remove limits", err)
	}
	a.undo()
	if files, err := os.ReadDir(filepath.Join(root, hookDir)); err != nil || len(files) != 0 {
		t.Fatal("orphaned hooks", files, err)
	}
}

func TestServiceHooksMigrate(t *testing.T) {
	f := newAccessUpgrade(t, accessHookV2)
	for path, body := range map[string]string{LimitHookPath: limitHook, LimitKeepPath: limitKeep} {
		if err := installManagedFile(filepath.Join(f.root, path), body); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkServiceHooks(f.root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(f.root, layout.Dir)); !os.IsNotExist(err) {
		t.Fatal("preflight created directories", err)
	}
	hookLayout(t, f.root)
	// 模拟入口交换前与清单交换后发生中断, 保留已在使用的旧脚本及其版本标记.
	for _, name := range []string{accessInputPath, AccessKeepPath} {
		h, err := hookFor(f.root, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.prepareDir(); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(h.target, h.target); err != nil {
			t.Fatal(err)
		}
		if name == AccessKeepPath {
			if err := layout.Exchange(h.entry, h.target); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 2 {
		if err := checkServiceHooks(f.root); err != nil {
			t.Fatal(err)
		}
		if err := migrateServiceHooks(f.root); err != nil {
			t.Fatal(err)
		}
		checkSystemHooks(t, f.root)
		f.expectHook(t, accessHookV2)
	}
	if err := f.checkManagementUpgrade(t.Context(), f.root); err != nil {
		t.Fatal(err)
	}
	if err := f.ensureManagementAccess(t.Context(), f.root); err != nil {
		t.Fatal(err)
	}
	f.expectHook(t, accessHook)
	checkSystemHooks(t, f.root)
}

func TestServiceHooksPreserveChanges(t *testing.T) {
	for _, tc := range []string{"edited", "entry", "target", "directory"} {
		t.Run(tc, func(t *testing.T) {
			root := t.TempDir()
			hookLayout(t, root)
			h, err := hookFor(root, LimitHookPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.ensure(limitHook); err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "edited":
				if err := os.WriteFile(h.target, []byte("custom"), 0600); err != nil {
					t.Fatal(err)
				}
			default:
				path := map[string]string{"entry": h.entry, "target": h.target, "directory": filepath.Dir(h.target)}[tc]
				if err := os.Rename(path, path+".user"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path+".user", path); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkServiceHooks(root); err == nil {
				t.Fatal("preflight accepted conflicting file")
			}
			if err := migrateServiceHooks(root); err == nil || trustedLimitFile(h.entry, h.name) {
				t.Fatal("accepted modified file")
			}
			c := &Client{limitRoot: root}
			_ = c.clearLimitAssets([]string{LimitHookPath})
			want := limitHook
			if tc == "edited" {
				want = "custom"
			}
			if data, err := os.ReadFile(h.entry); err != nil || string(data) != want {
				t.Fatal("changed administrator file", err)
			}
		})
	}
}

func TestServiceHookPartialWrite(t *testing.T) {
	root := t.TempDir()
	hookLayout(t, root)
	h, err := hookFor(root, LimitHookPath)
	if err != nil {
		t.Fatal(err)
	}
	// 创建和删除入口时中断, UCI 仍有规则则补入口, 其余情况只回收已核实的目标.
	if err := installManagedFile(h.target, limitHook); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ensure(limitHook); err != nil || !trustedLimitFile(h.entry, h.name) {
		t.Fatal("failed to restore system link", err)
	}
	if err := os.Rename(h.entry, filepath.Join(root, "saved-link")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := h.remove(limitHook); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(h.target); !os.IsNotExist(err) {
		t.Fatal("stale limit script", err)
	}
}
