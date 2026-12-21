package openwrt

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"capybara/internal/layout"
	"capybara/internal/rebootlock"
)

func installedFixture(t *testing.T) *testInstaller {
	t.Helper()
	s := newTestInstaller(t)
	if err := s.attempt(t); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *testInstaller) removeService(t *testing.T) {
	t.Helper()
	if err := s.uninstall(t.Context(), testInit); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{layout.Init, layout.Script, "/etc/init.d/.capybara-uninstall.pending", "/etc/rc.d/S95capybara", "/etc/rc.d/K10capybara"} {
		if _, err := os.Lstat(filepath.Join(s.root, name)); !os.IsNotExist(err) {
			t.Fatal("service file left behind", name, err)
		}
	}
	if s.running || s.respawning {
		t.Fatal("service still registered")
	}
}

func TestUninstallService(t *testing.T) {
	for _, state := range []string{"running", "stopped", "respawning", "interrupted", "missing-script"} {
		t.Run(state, func(t *testing.T) {
			s := installedFixture(t)
			switch state {
			case "respawning":
				s.running, s.respawning = false, true
			case "stopped":
				s.running = false
			case "interrupted":
				if err := os.Rename(s.init, s.script(testInit).pendingEntry()); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(s.root, "etc/rc.d/S95capybara")); err != nil {
					t.Fatal(err)
				}
			case "missing-script":
				if err := os.Remove(s.init); err != nil {
					t.Fatal(err)
				}
			}
			db := filepath.Join(s.root, layout.DataLink, "capybara.db")
			other := filepath.Join(s.root, "etc/rc.d/S42capybara")
			for _, path := range []string{db, other} {
				if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			s.removeService(t)
			s.removeService(t)
			for path, want := range map[string]string{db: "keep", other: "keep", s.program: testProgram} {
				if data, err := os.ReadFile(path); err != nil || string(data) != want {
					t.Fatal(path, err)
				}
			}
			if err := s.attempt(t); err != nil || !s.running || s.starts != 2 {
				t.Fatal("reinstall", err, s.starts)
			}
		})
	}
}

func TestUninstallConflicts(t *testing.T) {
	for _, name := range []string{"custom", "boot", "process", "stop", "install-lock", "reboot-lock"} {
		t.Run(name, func(t *testing.T) {
			s := installedFixture(t)
			switch name {
			case "custom":
				if err := os.WriteFile(s.init, []byte("custom"), 0755); err != nil {
					t.Fatal(err)
				}
			case "boot":
				path := filepath.Join(s.root, "etc/rc.d/K10capybara")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("custom", path); err != nil {
					t.Fatal(err)
				}
			case "process":
				s.run = func(cmd *exec.Cmd) error {
					if cmd.Path != "/bin/ubus" || cmd.Args[3] != "list" {
						t.Fatal(cmd.Args)
					}
					_, err := io.WriteString(cmd.Stdout, `{"capybara":{"instances":{"other":{"command":["/usr/bin/custom"]}}}}`)
					return err
				}
			case "stop":
				s.fail = "stop"
			default:
				path := "/var/run/capybara-install.lock"
				if name == "reboot-lock" {
					path = rebootlock.Path
				}
				lock, err := rebootlock.Exclusive(filepath.Join(s.root, path))
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Close()
			}
			err := s.uninstall(t.Context(), testInit)
			if err == nil || s.stops != 0 || !s.running {
				t.Fatal("unexpected removal", err, s.stops)
			}
			if (name == "install-lock" || name == "reboot-lock") && !errors.Is(err, rebootlock.ErrBusy) {
				t.Fatal(err)
			}
			if _, err := os.Stat(s.init); err != nil {
				t.Fatal(err)
			}
			if name == "stop" {
				s.fail = ""
				s.removeService(t)
			}
		})
	}
}

func TestServiceDirectoryConflict(t *testing.T) {
	for _, name := range []string{"etc/init.d", "etc/rc.d", "usr/bin", "opt/capybara"} {
		t.Run(name, func(t *testing.T) {
			s := installedFixture(t)
			path := filepath.Join(s.root, name)
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+".old", path); err != nil {
				t.Fatal(err)
			}
			if s.attempt(t) == nil || s.uninstall(t.Context(), testInit) == nil || s.stops != 0 {
				t.Fatal("accepted redirected directory")
			}
			if _, err := os.Stat(s.init); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLegacyServiceMigration(t *testing.T) {
	for _, mode := range []string{"uninstall", "migrate", "resume", "reinstall"} {
		t.Run(mode, func(t *testing.T) {
			s := newTestInstaller(t)
			if err := os.Rename(s.source, s.program); err != nil {
				t.Fatal(err)
			}
			s.source = s.program
			if err := os.WriteFile(s.init, []byte(testInit), 0755); err != nil {
				t.Fatal(err)
			}
			old, err := os.Stat(s.init)
			if err != nil {
				t.Fatal(err)
			}
			s.running = true
			switch mode {
			case "uninstall":
				s.removeService(t)
				return
			case "resume":
				if err := s.directories(true); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{layout.Program, layout.Script} {
					target := filepath.Join(s.root, name)
					if err := os.Symlink(target, target); err != nil {
						t.Fatal(err)
					}
				}
			case "reinstall":
				if err := os.Rename(s.init, s.script(testInit).pendingEntry()); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.attempt(t); err != nil || s.stops != 1 || !s.running {
				t.Fatal(err, s.stops, s.running)
			}
			if next, err := os.Stat(filepath.Join(s.root, layout.Script)); err != nil || !os.SameFile(old, next) {
				t.Fatal("legacy script changed", err)
			}
		})
	}
}
