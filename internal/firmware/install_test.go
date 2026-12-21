package firmware

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"capybara/internal/layout"
)

func TestInstallRejectsStaleOrModifiedFirmware(t *testing.T) {
	c, d := downloadFixture(t)
	image := stageFixture(t, c, d)
	old := d
	old.Identity = "changed"
	if err := c.Install(t.Context(), old, image); err != errChanged {
		t.Fatal(err)
	}
	guard := false
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == sysupgrade {
			guard = true
		}
		return probe(cmd, deviceJSON)
	}
	if err := os.WriteFile(image.path, []byte("corrupt OpenWrt image!"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.Install(t.Context(), d, image); err != errVerify || guard {
		t.Fatal(err, guard)
	}
	executableFixture(t, c.root, "/etc/apk/world")
	if err := c.Install(t.Context(), d, image); err != errChanged || guard {
		t.Fatal(err, guard)
	}
}

func TestInstallWithBackup(t *testing.T) {
	for _, fault := range []string{"verify", "traffic", "backup", "corrupt", "busy", "install", "handoff", "success"} {
		t.Run(fault, func(t *testing.T) {
			c, d := downloadFixture(t)
			image := stageFixture(t, c, d)
			target := filepath.Join(c.root, "tmp/sysupgrade.tgz")
			if fault == "busy" {
				if err := os.WriteFile(target, []byte("other"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var steps []string
			c.SaveTraffic = func(context.Context) error {
				steps = append(steps, "traffic")
				if fault == "traffic" {
					return errors.New("private command output")
				}
				return nil
			}
			c.run = func(cmd *exec.Cmd) error {
				if cmd.Path != sysupgrade {
					return probe(cmd, deviceJSON)
				}
				f := cmd.Args[1]
				steps = append(steps, f)
				switch f {
				case "-T":
					if !slices.Equal(cmd.Args, []string{sysupgrade, "-T", image.path}) {
						t.Fatal(cmd.Args)
					}
					if fault == "verify" {
						return os.ErrInvalid
					}
				case "-b":
					if fault == "backup" {
						return os.ErrPermission
					}
					if fault == "corrupt" {
						return os.WriteFile(cmd.Args[2], []byte("bad"), 0600)
					}
					data, err := os.ReadFile(nativeBackup(t, ""))
					if err != nil {
						t.Fatal(err)
					}
					return os.WriteFile(cmd.Args[2], data, 0600)
				case "-f":
					if len(cmd.Args) != 4 || cmd.Args[3] != image.path {
						t.Fatal(cmd.Args)
					}
					checkBackup(t, cmd.Args[2], layout.Data)
					if fi, err := os.Stat(target); err != nil || fi.Mode() != 0600 {
						t.Fatal(fi, err)
					}
					if fault == "handoff" {
						exe := filepath.Join(c.root, "proc/1/exe")
						if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink("/sbin/upgraded", exe); err != nil {
							t.Fatal(err)
						}
						return errors.New("shell stopped by upgraded")
					}
					if fault == "install" {
						return os.ErrPermission
					}
				default:
					t.Fatal("unexpected command", cmd.Args)
				}
				return nil
			}
			want := map[string]error{"verify": errVerify, "traffic": errTrafficBackup, "backup": errBackup, "corrupt": errBackup, "busy": errBusy, "install": errInstall}[fault]
			if err := c.Install(t.Context(), d, image); err != want {
				t.Fatal(err, want)
			}
			expected := []string{"-T", "traffic", "-b", "-f"}
			switch fault {
			case "verify":
				expected = expected[:1]
			case "traffic":
				expected = expected[:2]
			case "backup", "corrupt":
				expected = expected[:3]
			case "busy":
				expected = nil
			}
			if !slices.Equal(steps, expected) {
				t.Fatal(steps)
			}
			data, err := os.ReadFile(target)
			switch {
			case fault == "busy":
				if err != nil || string(data) != "other" {
					t.Fatal("changed existing backup")
				}
			case want == nil:
				if err != nil {
					t.Fatal("backup missing", err)
				}
				image.lock.Close()
				reclaim(filepath.Dir(target))
				if _, err := os.Stat(image.path); err != nil {
					t.Fatal("removed handoff image", err)
				}
			case !os.IsNotExist(err):
				t.Fatal("failed install left backup", err)
			}
		})
	}
}

func TestInterruptedHandoff(t *testing.T) {
	for _, state := range []string{"empty", "copied", "replaced", "upgrading"} {
		t.Run(state, func(t *testing.T) {
			c, d := downloadFixture(t)
			image := stageFixture(t, c, d)
			tmp := filepath.Join(c.root, "tmp")
			exe := filepath.Join(c.root, "proc/1/exe")
			init := "/sbin/procd"
			if state == "upgrading" {
				init = "/sbin/upgraded"
			}
			if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(init, exe); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(filepath.Dir(image.path), "handoff")
			target := filepath.Join(tmp, "sysupgrade.tgz")
			if err := os.WriteFile(marker, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if state == "replaced" {
				if err := os.WriteFile(target, []byte("other"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Link(marker, target); err != nil {
				t.Fatal(err)
			}
			if state == "copied" {
				if err := os.WriteFile(target, []byte("backup"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			reclaim(tmp)
			if _, err := os.Stat(target); err != nil {
				t.Fatal("active handoff", err)
			}
			image.lock.Close()
			for range 2 {
				reclaim(tmp)
				_, err := os.Stat(target)
				if os.IsNotExist(err) != (state == "empty") {
					t.Fatal("wrong backup discarded", err)
				}
				_, err = os.Stat(image.path)
				if os.IsNotExist(err) != (state == "empty" || state == "replaced") {
					t.Fatal("wrong image discarded", err)
				}
			}
		})
	}
}
