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

const (
	testProgram = "binary\x00\xff"
	testInit    = "#!/bin/sh /etc/rc.common\nSTART=95\nSTOP=10\nUSE_PROCD=1\n"
)

type testInstaller struct {
	serviceInstaller
	source, program, init string
	running, respawning   bool
	stops                 int
	starts, enables       int
	fail                  string
}

// 在临时根目录模拟 rc.common 的两个开机链接和 procd 进程状态.
func newTestInstaller(t *testing.T) *testInstaller {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"usr/bin", "etc/init.d", "etc/rc.d", "var/run"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	s := &testInstaller{
		serviceInstaller: serviceInstaller{root: root},
		source:           filepath.Join(root, "download"),
		program:          filepath.Join(root, "usr/bin/capybara"),
		init:             filepath.Join(root, "etc/init.d/capybara"),
	}
	if err := os.WriteFile(s.source, []byte(testProgram), 0755); err != nil {
		t.Fatal(err)
	}
	s.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/bin/ubus" {
			if len(cmd.Args) != 5 || cmd.Args[1] != "call" || cmd.Args[2] != "service" || cmd.Args[4] != serviceFilter {
				t.Fatal(cmd.Args)
			}
			switch cmd.Args[3] {
			case "list":
				reply := "{}"
				if s.running || s.respawning {
					reply = `{"capybara":{"instances":{"instance1":{"command":["/usr/bin/capybara"]}}}}`
				}
				_, err := io.WriteString(cmd.Stdout, reply)
				return err
			case "delete":
				if s.fail == "stop" {
					return errors.New("cannot stop")
				}
				s.running, s.respawning = false, false
				s.stops++
				return nil
			}
		}
		if cmd.Path != s.init || len(cmd.Args) != 2 {
			t.Fatal("unexpected command", cmd.Args)
		}
		action := cmd.Args[1]
		if action == s.fail {
			return errors.New("service unavailable")
		}
		switch action {
		case "running":
			if !s.running {
				return cronInactive{}
			}
		case "start":
			// rc.common 可能在进程提前退出或仅建立一条链接时仍返回成功.
			if s.fail != "exited" {
				s.running = true
				s.starts++
			}
		case "enabled", "enable":
			for _, name := range []string{"S95capybara", "K10capybara"} {
				if action == "enable" && s.fail == "partial" && name == "K10capybara" {
					return nil
				}
				link := filepath.Join(root, "etc/rc.d", name)
				if target, _ := os.Readlink(link); target == "../init.d/capybara" {
					continue
				}
				if action == "enabled" {
					return cronInactive{}
				}
				if err := os.Symlink("../init.d/capybara", link); err != nil {
					t.Fatal(err)
				}
			}
			if action == "enable" {
				s.enables++
			}
		default:
			t.Fatal("unexpected action", action)
		}
		return nil
	}
	return s
}

func (s *testInstaller) attempt(t *testing.T) error {
	t.Helper()
	f, err := os.Open(s.source)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return s.install(t.Context(), f, testInit)
}

func TestInstallService(t *testing.T) {
	for _, from := range []string{"download", "installed"} {
		t.Run(from, func(t *testing.T) {
			s := newTestInstaller(t)
			if from == "installed" {
				if err := os.Rename(s.source, s.program); err != nil {
					t.Fatal(err)
				}
				s.source = s.program
			}
			files := make(map[string]os.FileInfo)
			files[s.source], _ = os.Stat(s.source)
			if err := s.attempt(t); err != nil || s.starts != 1 || s.enables != 1 {
				t.Fatal("install", err, s.starts, s.enables)
			}
			for path, target := range map[string]string{s.program: layout.Program, s.init: layout.Script, filepath.Join(s.root, layout.DataLink): layout.Data} {
				if link, err := os.Readlink(path); err != nil || link != filepath.Join(s.root, target) {
					t.Fatal(path, link, err)
				}
			}
			for path, want := range map[string]string{s.program: testProgram, s.init: testInit} {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != want {
					t.Fatal(path, err, data)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode() != 0755 {
					t.Fatal(path, info, err)
				}
				if path != s.source {
					files[path] = info
				}
			}
			if err := s.attempt(t); err != nil || s.starts != 1 || s.enables != 1 {
				t.Fatal("reinstalled running service", err, s.starts, s.enables)
			}
			for path, old := range files {
				if info, err := os.Stat(path); err != nil || !os.SameFile(old, info) {
					t.Fatal("replaced", path, err)
				}
			}
			s.running = false
			if err := s.attempt(t); err != nil || s.starts != 2 || s.enables != 1 {
				t.Fatal("stopped service", err, s.starts, s.enables)
			}
		})
	}
}

func TestInstallServiceConflicts(t *testing.T) {
	const other = "external" // 与测试程序等长, 确认按内容核对.
	for _, name := range []string{"usr/bin/capybara", "etc/init.d/capybara", "etc/rc.d/S95capybara", "etc/rc.d/K10capybara"} {
		t.Run(name, func(t *testing.T) {
			s := newTestInstaller(t)
			path := filepath.Join(s.root, name)
			if path == s.program || path == s.init {
				if err := os.WriteFile(path, []byte(other), 0755); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(other, path); err != nil {
				t.Fatal(err)
			}
			s.run = func(cmd *exec.Cmd) error {
				t.Fatalf("ran command with conflicting file: %v", cmd.Args)
				return nil
			}
			if err := s.attempt(t); err == nil {
				t.Fatal("accepted conflicting file")
			}
			data, _ := os.ReadFile(path)
			link, _ := os.Readlink(path)
			if string(data) != other && link != other {
				t.Fatal("lost custom file", path)
			}
			if _, err := os.Stat(s.program); path != s.program && !os.IsNotExist(err) {
				t.Fatal("published program despite conflict", err)
			}
		})
	}
}

func TestInstallServiceRetry(t *testing.T) {
	for _, fail := range []string{"running", "start", "enabled", "enable", "exited", "partial"} {
		t.Run(fail, func(t *testing.T) {
			s := newTestInstaller(t)
			s.fail = fail
			for range 2 {
				if err := s.attempt(t); err == nil {
					t.Fatal("accepted incomplete service state")
				}
			}
			s.fail = ""
			if err := s.attempt(t); err != nil || s.starts != 1 || s.enables != 1 {
				t.Fatal("retry", err, s.starts, s.enables)
			}
		})
	}
}

func TestInstallRechecksAfterStart(t *testing.T) {
	for _, change := range []string{"exited", "edited"} {
		t.Run(change, func(t *testing.T) {
			s := newTestInstaller(t)
			run := s.run
			s.run = func(cmd *exec.Cmd) error {
				action := cmd.Args[1]
				err := run(cmd)
				switch {
				case change == "exited" && action == "enable":
					s.running = false
				case change == "edited" && action == "start":
					if err := os.WriteFile(s.init, []byte("custom"), 0755); err != nil {
						t.Fatal(err)
					}
				}
				return err
			}
			if err := s.attempt(t); err == nil {
				t.Fatal("accepted changed service state")
			}
			if change == "edited" && s.enables != 0 {
				t.Fatal("enabled a modified script")
			}
		})
	}
}

func TestInstallServiceBusy(t *testing.T) {
	s := newTestInstaller(t)
	lock, err := rebootlock.Exclusive(filepath.Join(s.root, "var/run/capybara-install.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := s.attempt(t); !errors.Is(err, rebootlock.ErrBusy) {
		t.Fatal("concurrent install", err)
	}
	if _, err := os.Stat(s.program); !os.IsNotExist(err) {
		t.Fatal("published program during concurrent install", err)
	}
}

func TestInstallPreservesOtherInstance(t *testing.T) {
	s := newTestInstaller(t)
	s.run = func(cmd *exec.Cmd) error {
		if cmd.Path != "/bin/ubus" || cmd.Args[3] != "list" {
			t.Fatal(cmd.Args)
		}
		_, err := io.WriteString(cmd.Stdout, `{"capybara":{"instances":{"custom":{"command":["/usr/bin/other"]}}}}`)
		return err
	}
	if err := s.attempt(t); err == nil {
		t.Fatal("accepted conflicting procd instance")
	}
	if _, err := os.Lstat(s.program); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
