package rebootlock

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestLockAcrossExec(t *testing.T) {
	const key = "CAPYBARA_TEST_TRANSITION"
	if path := os.Getenv(key); path != "" {
		guard := Transition{Path: path}
		defer guard.End()
		if os.Getenv(inheritedFD) == "" {
			if err := guard.Begin(); err != nil {
				t.Fatal(err)
			}
			t.Fatal(guard.Handoff(func() error {
				return syscall.Exec(os.Args[0], os.Args, os.Environ())
			}))
		}
		if _, err := Reboot(path); !errors.Is(err, ErrBusy) {
			t.Fatal("exec dropped lock", err)
		}
		if err := guard.Begin(); err != nil || os.Getenv(inheritedFD) != "" {
			t.Fatal("failed to claim lock", err)
		}
		if _, err := Reboot(path); !errors.Is(err, ErrBusy) {
			t.Fatal("startup lock missing", err)
		}
		guard.End()
		f, err := Reboot(path)
		if err != nil {
			t.Fatal("lock leaked after startup", err)
		}
		f.Close()
		return
	}
	path := filepath.Join(t.TempDir(), "restart.lock")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLockAcrossExec$")
	cmd.Env = append(os.Environ(), key+"="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func TestHandoffFailure(t *testing.T) {
	guard := Transition{Path: filepath.Join(t.TempDir(), "restart.lock")}
	if err := guard.Begin(); err != nil {
		t.Fatal(err)
	}
	defer guard.End()
	err := guard.Handoff(func() error { return os.ErrInvalid })
	if !errors.Is(err, os.ErrInvalid) || os.Getenv(inheritedFD) != "" {
		t.Fatal("failed exec left handoff state", err)
	}
	if _, err := Reboot(guard.Path); !errors.Is(err, ErrBusy) {
		t.Fatal("failed exec dropped lock", err)
	}
	guard.End()
	f, err := Reboot(guard.Path)
	if err != nil {
		t.Fatal("failed exec retained lock", err)
	}
	f.Close()
}
