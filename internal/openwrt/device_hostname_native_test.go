package openwrt

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// 启动和重载都会重新从 UCI 构造 dhcp-host. 只抽取系统的记录生成函数,
// 以临时目录接收输出, 交给 dnsmasq --test 校验, 保持系统服务和网络处于原状态.
func nativeDeviceHost(t *testing.T, dir string) func(string) {
	t.Helper()
	if _, err := os.Stat(dnsmasqService); err != nil {
		t.Skip("requires OpenWrt dnsmasq")
	}
	const generate = `
. /lib/functions.sh
cd "$1" || exit 1
sed -n '/^dhcp_host_add() {/,/^}/p' /etc/init.d/dnsmasq > host.sh
. ./host.sh
DNSMASQ_DHCP_VER=4
HOSTFILE_TMP="$1/hosts"
xappend() { echo "${1#--}"; }
config_load "$1/dhcp" || exit 1
config_foreach dhcp_host_add host > dnsmasq.conf || exit 1
/usr/sbin/dnsmasq --test --conf-file="$1/dnsmasq.conf"
`
	ctx := t.Context()
	return func(want string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", generate, "check", dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("dnsmasq: %s %v", out, err)
		}
		if data, err := os.ReadFile(dir + "/dnsmasq.conf"); err != nil || strings.TrimSpace(string(data)) != want {
			t.Fatalf("dhcp-host: %s %v", data, err)
		}
	}
}

func TestDeviceHostnameNative(t *testing.T) {
	c, dir := isolatedDeviceHostname(t, "config dnsmasq 'main'\n option domain 'lan'\n")
	ctx, check := t.Context(), nativeDeviceHost(t, dir)
	state, err := c.DeviceHostname(ctx, laptopMAC)
	if err != nil {
		t.Fatal(err)
	}
	// 每次用新的系统进程读取落盘配置, 覆盖卡皮巴拉停运, 重新加载和清空名称.
	for _, name := range []string{"Jupiter", "Office", ""} {
		state, err = c.SetDeviceHostname(ctx, laptopMAC, state.Revision, name)
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if name != "" {
			want = "dhcp-host=" + laptopMAC + "," + name
		}
		check(want)
		check(want)
	}
}
