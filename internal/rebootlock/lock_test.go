package rebootlock

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMutualExclusion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard")
	first, err := Activity(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Activity(path)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	if _, err := Reboot(path); !errors.Is(err, ErrBusy) {
		t.Fatal("another activity is still running", err)
	}
	second.Close()
	lock, err := Reboot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := Activity(path); !errors.Is(err, ErrBusy) {
		t.Fatal("reboot must block new writes", err)
	}
	if _, err := Reboot(path); !errors.Is(err, ErrBusy) {
		t.Fatal("second reboot overlapped", err)
	}
}

func TestProcessExit(t *testing.T) {
	if path := os.Getenv("CAPYBARA_TEST_ACTIVITY"); path != "" {
		// 模拟进程退出时跳过所有 defer, 由内核回收锁.
		lock, err := Activity(path)
		if err != nil {
			os.Exit(2)
		}
		defer lock.Close()
		if _, err := Reboot(path); !errors.Is(err, ErrBusy) {
			os.Exit(3)
		}
		os.Exit(0)
	}
	path := filepath.Join(t.TempDir(), "reboot.lock")
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessExit$")
	cmd.Env = append(os.Environ(), "CAPYBARA_TEST_ACTIVITY="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	lock, err := Reboot(path)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
	if err := os.Symlink(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	if _, err := Activity(path + ".link"); err == nil {
		t.Fatal("followed a symlink")
	}
}
