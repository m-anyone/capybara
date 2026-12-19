package openwrt

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/rebootlock"
)

// 在 OpenWrt 上执行实际的 ucode 和 shell. 所有外部副作用均定向到临时目录.
func TestCronGuardUCode(t *testing.T) {
	if _, err := os.Stat("/usr/bin/ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "activity")
	cmd := strings.NewReplacer(
		rebootlock.Path, path,
		"/sbin/reboot", "echo reboot >> ran",
		`/usr/bin/logger -p user.info -t \"capybara[$$]\"`, "cat >> log",
	).Replace(scheduledCommand)
	if strings.Contains(cmd, "/sbin/reboot") || strings.Contains(cmd, "/usr/bin/logger") ||
		strings.Contains(cmd, rebootlock.Path) || strings.ContainsAny(cmd, "\r\n%") {
		t.Fatal("unsafe test command")
	}
	run := func() {
		t.Helper()
		check := exec.Command("/bin/sh", "-c", cmd)
		check.Dir = dir
		if out, err := check.CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatal(err, string(out))
		}
	}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// 模拟服务停止, 首次执行时由 cron 创建锁文件.
	run()
	lock, err := rebootlock.Activity(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	run()
	if read("ran") != "reboot\n" || !strings.Contains(read("log"), "busy") {
		t.Fatal("busy task", read("log"))
	}
	lock.Close()
	run()
	if read("ran") != "reboot\nreboot\n" || strings.Count(read("log"), "skipped") != 1 {
		t.Fatal("subsequent task failed")
	}
}
