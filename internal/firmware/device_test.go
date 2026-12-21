package firmware

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const deviceJSON = `{"distribution":"OpenWrt","version":"25.12.6","revision":"r33311-981c978eff","target":"armsr/armv8","board":"qemu-qemu-virtual-machine","rootfs":"squashfs","server":"https://sysupgrade.openwrt.org","options":{}}`

func executableFixture(t *testing.T, root, path string) {
	t.Helper()
	file := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(path), 0755); err != nil {
		t.Fatal(err)
	}
}

func probe(cmd *exec.Cmd, data string) error {
	if !slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", inspectCode}) {
		return errors.New("unexpected command")
	}
	_, err := io.WriteString(cmd.Stdout, data)
	return err
}

func TestDevice(t *testing.T) {
	c := New(nil)
	c.root = t.TempDir()
	board := deviceJSON
	c.run = func(cmd *exec.Cmd) error { return probe(cmd, board) }
	check := func(supported, needsSetup bool) Device {
		t.Helper()
		d, err := c.Inspect(t.Context())
		if err != nil || (d.Unsupported == "") != supported || d.NeedsSetup != needsSetup {
			t.Fatalf("%+v %v", d, err)
		}
		return d
	}
	check(false, true)
	executableFixture(t, c.root, sysupgrade)
	check(false, true)
	executableFixture(t, c.root, apk)
	check(true, true)
	executableFixture(t, c.root, owut)
	d := check(true, false)
	for old, next := range map[string]string{
		"OpenWrt": "derivative", "25.12.6": "SNAPSHOT", "squashfs": "tmpfs",
		`"options":{}`: `"options":{"init_script":"private"}`, "https://sysupgrade.openwrt.org": "http://mirror.invalid",
	} {
		board = strings.Replace(deviceJSON, old, next, 1)
		check(false, false)
	}
	board = deviceJSON
	if check(true, false) != d {
		t.Fatal("unexpected device change")
	}
	executableFixture(t, c.root, "/lib/apk/db/installed")
	if check(true, false) == d {
		t.Fatal("package change not detected")
	}
	board = "{}"
	if _, err := c.Inspect(t.Context()); err != errBoard {
		t.Fatal("invalid board", err)
	}
}

func TestSetupOnlyWhenMissing(t *testing.T) {
	for _, manager := range []string{apk, opkg} {
		c := New(nil)
		c.root = t.TempDir()
		executableFixture(t, c.root, sysupgrade)
		executableFixture(t, c.root, manager)
		var commands []string
		fail := true
		c.run = func(cmd *exec.Cmd) error {
			if cmd.Path == "/usr/bin/ucode" {
				return probe(cmd, deviceJSON)
			}
			commands = append(commands, strings.Join(cmd.Args, " "))
			if fail {
				return os.ErrPermission
			}
			if cmd.Args[len(cmd.Args)-1] == "owut" {
				executableFixture(t, c.root, owut)
			}
			return nil
		}
		d, err := c.Inspect(t.Context())
		if err != nil || !d.NeedsSetup || len(commands) > 0 {
			t.Fatal(d, err, commands)
		}
		if err := c.Setup(t.Context(), d); err != errSetup {
			t.Fatal(err)
		}
		fail = false
		commands = nil
		if err := c.Setup(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		if err := c.Setup(t.Context(), d); err != errChanged {
			t.Fatal("replayed stale setup", err)
		}
		want := []string{apk + " --update-cache add owut"}
		if manager == opkg {
			want = []string{opkg + " update", opkg + " install owut"}
		}
		if !slices.Equal(commands, want) {
			t.Fatal(commands)
		}
	}
}

func TestMessage(t *testing.T) {
	if Message(context.DeadlineExceeded) == "" || Message(errVerify) != string(errVerify) || strings.Contains(Message(errors.New("private")), "private") {
		t.Fatal("unsafe message")
	}
}

func TestAdditionalFeeds(t *testing.T) {
	c := New(nil)
	c.root = t.TempDir()
	dir := filepath.Join(c.root, "/etc/apk/repositories.d")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("distfeeds.list", "https://downloads.openwrt.org/")
	write("customfeeds.list", "# https://mirror.invalid/")
	if c.customBuild(nil) {
		t.Fatal("default feeds")
	}
	write("customfeeds.list", "# other\n https://mirror.invalid")
	if !c.customBuild(nil) {
		t.Fatal("missed external repository")
	}
}
