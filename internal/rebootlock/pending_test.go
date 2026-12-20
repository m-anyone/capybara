package rebootlock

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRebootPendingTimeout(t *testing.T) {
	const start = 500
	for _, tc := range []struct {
		now  int64
		want bool
	}{{start - 1, false}, {start, true}, {start + 29, true}, {start + 30, false}, {start + 31, false}} {
		if pendingAt(start, tc.now) != tc.want {
			t.Fatalf("start=%d, now=%d, want pending=%v", start, tc.now, tc.want)
		}
	}
}

func TestRebootCommandFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard")
	failed := errors.New("command failed")
	err := Request(path, func() error {
		if b, err := os.ReadFile(path); err != nil || len(b) == 0 {
			t.Fatal("expected marker before command", err)
		}
		if _, err := Activity(path); !errors.Is(err, ErrBusy) {
			t.Fatalf("command lost exclusive lock: %v", err)
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatal(err)
	}
	lock, err := Activity(path)
	if err != nil {
		t.Fatal("failed command blocked new work", err)
	}
	lock.Close()
}

func TestRebootPendingProcessExit(t *testing.T) {
	const key = "CAPYBARA_TEST_REBOOT_GUARD"
	if path := os.Getenv(key); path != "" {
		// 命令发出时模拟服务中断, 跳过所有 defer.
		_ = Request(path, func() error {
			os.Exit(0)
			return nil
		})
		os.Exit(2)
	}
	path := filepath.Join(t.TempDir(), "guard")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRebootPendingProcessExit$")
	cmd.Env = append(os.Environ(), key+"="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, acquire := range []func(string) (*os.File, error){Activity, Reboot} {
		if _, err := acquire(path); !errors.Is(err, ErrPending) || !errors.Is(err, ErrBusy) {
			t.Fatal("pending reboot should block work after process exit", err)
		}
	}
	// 新开机时 /var/run 为空. 同一个路径立即可以再次使用.
	if err := os.Rename(path, path+".previous"); err != nil {
		t.Fatal(err)
	}
	lock, err := Activity(path)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
}
