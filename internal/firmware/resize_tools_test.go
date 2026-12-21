package firmware

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func resizeStage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestResizeToolsLocal(t *testing.T) {
	c := New(nil)
	c.root = t.TempDir()
	dir := resizeStage(t)
	tools := filepath.Join(dir, "tools")
	for _, name := range []string{apk, "/sbin/resize2fs", "/usr/sbin/e2fsck"} {
		executableFixture(t, c.root, name)
	}
	c.run = func(cmd *exec.Cmd) error {
		want := []string{"/bin/sh", "-c", copyResizeTools, "resize-tools", tools, "/sbin/resize2fs", "/usr/sbin/e2fsck"}
		if cmd.Dir != tools || !slices.Equal(cmd.Args, want) {
			t.Fatal(cmd.Args, cmd.Dir)
		}
		// 在隔离目录模拟 install_bin 创建指向旧系统的绝对链接.
		cmd.Args[2] = strings.Replace(copyResizeTools, ". /lib/upgrade/common.sh", `
install_bin() {
	mkdir -p "$RAM_ROOT/usr/lib"
	ln -s "$1" "$RAM_ROOT/usr/lib/${1##*/}.so"
	ln -s "$1" "$RAM_ROOT/usr/sbin/${1##*/}"
}`, 1)
		for i := 5; i < len(cmd.Args); i++ {
			cmd.Args[i] = filepath.Join(c.root, cmd.Args[i])
		}
		return cmd.Run()
	}
	if err := c.prepareResizeTools(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"usr/lib/resize2fs.so", "usr/lib/e2fsck.so", "usr/sbin/resize2fs", "usr/sbin/e2fsck"} {
		if fi, err := os.Lstat(filepath.Join(tools, name)); err != nil || !fi.Mode().IsRegular() {
			t.Fatal(name, err)
		}
	}
}

const testResizeFeed = "https://downloads.openwrt.org/releases/25.12.6/targets/armsr/armv8/packages/packages.adb\n"

func TestResizeToolsAPK(t *testing.T) {
	c := New(nil)
	c.root = t.TempDir()
	executableFixture(t, c.root, apk)
	const feeds = "/etc/apk/repositories.d/distfeeds.list"
	const key = "/etc/apk/keys/openwrt-25.12.pem"
	files := map[string]string{
		feeds: "# OpenWrt\n" + testResizeFeed, key: "release key", "/etc/apk/arch": "aarch64_generic\n",
	}
	for name, data := range files {
		dst := filepath.Join(c.root, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	executableFixture(t, c.root, "/etc/apk/keys/other.pem")
	for _, state := range []string{"failed", "incomplete", "success"} {
		dir := resizeStage(t)
		tools := filepath.Join(dir, "tools")
		c.run = func(cmd *exec.Cmd) error {
			want := []string{apk, "--root", tools, "--no-cache", "--no-scripts", "--initdb", "add", "resize2fs"}
			if cmd.Dir != tools || !privateDir(tools) || !slices.Equal(cmd.Args, want) {
				t.Fatal(cmd.Args, cmd.Dir)
			}
			for name, data := range files {
				if b, err := os.ReadFile(filepath.Join(tools, name)); err != nil || string(b) != data {
					t.Fatal(name, err)
				}
			}
			if _, err := os.Stat(filepath.Join(tools, "/etc/apk/keys/other.pem")); !os.IsNotExist(err) {
				t.Fatal("unrelated signing key")
			}
			if state == "failed" {
				return os.ErrPermission
			}
			executableFixture(t, tools, "/usr/sbin/resize2fs")
			if state == "success" {
				executableFixture(t, tools, "/usr/sbin/e2fsck")
			}
			return nil
		}
		err := c.prepareResizeTools(t.Context(), dir)
		if state == "success" && err != nil || state != "success" && err != errResizeTools {
			t.Fatal(state, err)
		}
	}
	c.run = func(*exec.Cmd) error { t.Fatal("unexpected execution"); return nil }
	for _, extra := range []string{
		"https://mirror.example.org/\n", strings.Replace(testResizeFeed, "https:", "http:", 1),
		strings.Replace(testResizeFeed, "25.12", "24.10", 1), " --allow-untrusted",
	} {
		if err := os.WriteFile(filepath.Join(c.root, feeds), []byte(testResizeFeed+extra), 0644); err != nil {
			t.Fatal(err)
		}
		if err := c.prepareResizeTools(t.Context(), resizeStage(t)); err != errResizeTools {
			t.Fatal(extra, err)
		}
	}
}

func TestResizeToolsUnavailable(t *testing.T) {
	c := New(nil)
	c.root = t.TempDir()
	executableFixture(t, c.root, opkg)
	c.run = func(*exec.Cmd) error { t.Fatal("unexpected execution"); return nil }
	dir := resizeStage(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.prepareResizeTools(ctx, dir); err != context.Canceled {
		t.Fatal(err)
	}
	if err := c.prepareResizeTools(t.Context(), dir); err != errResizeMissing {
		t.Fatal(err)
	}
	if err := c.prepareResizeTools(t.Context(), dir); err != errStorage {
		t.Fatal(err)
	}
}
