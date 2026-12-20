package openwrt

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

// 只在新网络命名空间中运行. 命名空间创建失败时系统会直接拒绝启动子进程.
func kernelWiFiRules(t *testing.T, batch, probe string) string {
	t.Helper()
	if _, err := exec.LookPath("nft"); err != nil || os.Geteuid() != 0 {
		t.Skip("requires OpenWrt nft and root")
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-ec", "nft -f -\n"+probe+"\nnft -n list table inet capybara_wire")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	cmd.Stdin = strings.NewReader("table inet fw4 {\n " + accessTable + "}\n" + batch)
	out, err := cmd.CombinedOutput()
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EINVAL) {
		t.Skip("requires network namespaces")
	}
	if err != nil {
		t.Fatalf("failed to load rules: %v %s", err, out)
	}
	return string(out)
}

func TestWiFiLimitKernel(t *testing.T) {
	const args = `"br-lan", [], [], [80], null, false, `
	batch := accessRuleBatch(t, args+`{
    cbw12345678:{upload:1,download:10000000}, cbw12345679:{upload:1024,download:1000}
}`, true)
	table := kernelWiFiRules(t, batch, "")
	if !wifiLimitActive(table, "cbw12345678", WiFiLimit{Upload: 1, Download: 10_000_000}) ||
		!wifiLimitActive(table, "cbw12345679", WiFiLimit{Upload: 1024, Download: 1000}) {
		t.Fatalf("unexpected kernel limits: %s", table)
	}
	// 分别在回环口测上下行. 两个本地数据包超过 64 KiB 突发额度后, 核对丢包计数.
	dropped := regexp.MustCompile(`counter packets [1-9][0-9]* bytes [0-9]+ drop comment "cb-limit-`)
	for _, rate := range []WiFiLimit{{Upload: 1}, {Download: 1}} {
		args := args + fmt.Sprintf("{cbw12345678:{upload:%d,download:%d}}", rate.Upload, rate.Download)
		batch := strings.ReplaceAll(accessRuleBatch(t, args, true), "br-cbw12345678", "lo")
		table := kernelWiFiRules(t, batch, `ip link set lo up
ping -n -c 2 -s 40000 -w 2 127.0.0.1 >/dev/null || true`)
		if !dropped.MatchString(table) {
			t.Fatalf("missing packet drops for %+v: %s", rate, table)
		}
	}
}
