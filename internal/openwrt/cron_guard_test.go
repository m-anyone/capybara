package openwrt

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
	pause := filepath.Join(dir, "import-pending")
	cmd := strings.NewReplacer(
		rebootlock.Path, path,
		importRebootMarker, pause,
		"/sbin/reboot", "echo reboot >> ran",
		`/usr/bin/logger -p user.info -t \"capybara[$$]\"`, "cat >> log",
	).Replace(scheduledCommand)
	if strings.Contains(cmd, "/sbin/reboot") || strings.Contains(cmd, "/usr/bin/logger") ||
		strings.Contains(cmd, rebootlock.Path) || strings.Contains(cmd, importRebootMarker) || strings.ContainsAny(cmd, "\r\n%") {
		t.Fatal("unsafe test command")
	}
	run := func(command string, want int) {
		t.Helper()
		check := exec.Command("/bin/sh", "-c", command)
		check.Dir = dir
		if out, err := check.CombinedOutput(); check.ProcessState.ExitCode() != want || len(out) > 0 {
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
	clearPending := func() {
		t.Helper()
		if err := os.Truncate(path, 0); err != nil {
			t.Fatal(err)
		}
	}
	// 模拟服务停止, 首次执行由 cron 创建锁文件. 进程退出后 Go 和 cron 都尊重标记.
	run(cmd, 0)
	if lock, err := rebootlock.Activity(path); !errors.Is(err, rebootlock.ErrPending) {
		t.Fatal("scheduled reboot allowed new work", lock, err)
	}
	run(cmd, 0)
	if read("ran") != "reboot\n" || !strings.Contains(read("log"), "busy") {
		t.Fatal("repeated reboot", read("log"))
	}
	clearPending()
	lock, err := rebootlock.Activity(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	run(cmd, 0)
	if read("ran") != "reboot\n" || !strings.Contains(read("log"), "busy") {
		t.Fatal("busy task", read("log"))
	}
	lock.Close()
	// 手动重启留下的标记同样阻止 cron. 推进模拟的开机时间, 到期后正常执行.
	if err := rebootlock.Request(path, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	start, err := strconv.Atoi(read("activity"))
	if err != nil {
		t.Fatal(err)
	}
	run(cmd, 0)
	clock := strings.ReplaceAll(cmd, "/proc/uptime", "uptime")
	for _, age := range []int{rebootlock.PendingSeconds - 1, rebootlock.PendingSeconds} {
		if err := os.WriteFile(filepath.Join(dir, "uptime"), []byte(strconv.Itoa(start+age)+".00 0.00\n"), 0600); err != nil {
			t.Fatal(err)
		}
		run(clock, 0)
	}
	if read("ran") != "reboot\nreboot\n" || strings.Count(read("log"), "skipped") != 4 {
		t.Fatal("unexpected retry", read("ran"), read("log"))
	}
	// 重启命令失败后立即允许写入, 下一次任务仍可正常执行.
	clearPending()
	run(strings.ReplaceAll(cmd, "echo reboot >> ran", "exit 7"), 7)
	if read("activity") != "" {
		t.Fatal("failed reboot retained marker")
	}
	run(cmd, 0)
	if strings.Count(read("ran"), "reboot") != 3 {
		t.Fatal("retry failed")
	}
	// 模拟断电清空 /var/run. cron 先于服务启动时仍能识别待恢复的重启计划.
	clearPending()
	if err := pauseImportReboot(pause, true); err != nil {
		t.Fatal(err)
	}
	run(cmd, 0)
	if strings.Count(read("ran"), "reboot") != 3 || strings.Count(read("log"), "skipped") != 5 {
		t.Fatal("ran interrupted plan", read("log"))
	}
	if err := pauseImportReboot(pause, false); err != nil {
		t.Fatal(err)
	}
	run(cmd, 0)
	if strings.Count(read("ran"), "reboot") != 4 {
		t.Fatal("plan still paused")
	}
}
