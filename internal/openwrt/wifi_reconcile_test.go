package openwrt

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// 真实 UCI 只使用临时配置、覆盖和暂存目录, 通过正式建网脚本生成待核对的配置段.
func TestWiFiReconcileUCI(t *testing.T) {
	binary, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	dir := t.TempDir()
	for _, sub := range []string{"delta", "overlay"} {
		if err := os.Mkdir(dir+"/"+sub, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(t *testing.T, name, data string) {
		t.Helper()
		if err := os.WriteFile(dir+"/"+name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(t *testing.T, name string) string {
		t.Helper()
		data, err := os.ReadFile(dir + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	isolate := strings.NewReplacer(
		"/etc/config/", dir+"/", "/sys/class/net/", dir+"/net/",
		"uci.cursor()", fmt.Sprintf("uci.cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay"),
	)
	run := func(t *testing.T, script, input, want string) {
		t.Helper()
		body := isolate.Replace(script)
		if strings.Contains(body, "/etc/") || strings.Contains(body, "/sys/") || strings.Contains(body, "cursor()") {
			t.Fatal("expected isolated UCI paths")
		}
		cmd := exec.CommandContext(t.Context(), binary, "-e", body)
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		var reply struct{ State string }
		if err != nil || json.Unmarshal(out, &reply) != nil || reply.State != want {
			t.Fatalf("want %s, got %s (%v)", want, out, err)
		}
	}
	const zone = `{"gateway":"192.168.240.1","ports":"80 443 9000","internet":true,"lan":false,"admin":true}`
	const create = `{"name":"cbw1234abcd","after":` + zone + `}`
	const add = `{"action":"add","name":"cbw1234abcd","zone":` + zone + `}`
	const del = `{"action":"delete","name":"cbw1234abcd","zone":` + zone + `}`
	const ap = "\nconfig wifi-iface 'low'\n option mode 'ap'\n option network 'cbw1234abcd'\n option device 'radio0'\n"
	const dual = ap + "\nconfig wifi-iface 'high'\n option mode 'ap'\n list network 'cbw1234abcd'\n option device 'radio1'\n"
	base := map[string]string{
		"wireless": testRadios,
		"network":  "config interface 'lan'\n option device 'br-lan'\n",
		"dhcp":     "config dhcp 'lan'\n option interface 'lan'\n",
		"firewall": "config zone 'lan'\n option name 'lan'\n list network 'lan'\nconfig zone 'wan'\n option name 'wan'\n list network 'wan'\n",
	}
	for pkg, data := range base {
		write(t, pkg, data)
	}
	run(t, localWiFiCode, create, "applied")
	full := map[string]string{}
	for pkg := range base {
		full[pkg] = read(t, pkg)
	}
	restore := func(t *testing.T) {
		for pkg, data := range full {
			write(t, pkg, data)
		}
	}
	const marker = "cbw1234abcd"
	checkRemoved := func(t *testing.T, action string) {
		t.Helper()
		run(t, wifiReconcileCode, action, "removed")
		// 完成清理后再次启动, 同样可以确认并结束本次恢复.
		run(t, wifiReconcileCode, action, "removed")
		for pkg := range full {
			data := read(t, pkg)
			if strings.Contains(data, marker) || !strings.Contains(data, "lan") {
				t.Fatalf("%s: unexpected config %s", pkg, data)
			}
		}
	}
	for _, tc := range []struct {
		name, action string
		missing      []string
	}{
		{"add-before-network", add, []string{"network", "dhcp", "firewall"}},
		{"add-network", add, []string{"dhcp", "firewall"}},
		{"add-dhcp", add, []string{"firewall"}},
		{"add-before-wireless", add, nil},
		{"delete-after-wireless", del, nil},
		{"delete-network", del, []string{"network"}},
		{"delete-dhcp", del, []string{"network", "dhcp"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restore(t)
			for _, pkg := range tc.missing {
				write(t, pkg, base[pkg])
			}
			checkRemoved(t, tc.action)
		})
	}
	t.Run("interrupted-recovery", func(t *testing.T) {
		restore(t)
		const commit = "if (!cfg.commit(pkg)) exit(1);"
		cut := strings.Replace(wifiReconcileCode, commit, commit+` done("cut");`, 1)
		run(t, cut, del, "cut")
		run(t, cut, del, "cut")
		checkRemoved(t, del)
	})

	// 冲突或已有 AP 引用时, 四份配置均应逐字节保留.
	for _, tc := range []struct{ name, action, pkg, extra, want string }{
		{"dual-add", add, "wireless", dual, "retained"},
		{"delete-before-wireless", del, "wireless", ap, "retained"},
		{"station", add, "wireless", "config wifi-iface\n option mode 'sta'\n list network 'cbw1234abcd'\n", "conflict"},
		{"shared", del, "wireless", "config wifi-iface\n option mode 'ap'\n option network 'lan cbw1234abcd'\n", "conflict"},
		{"wireless-bridge", del, "wireless", "config wifi-iface\n option bridge 'br-cbw1234abcd'\n", "conflict"},
		{"wireless-vlan", add, "wireless", "config wifi-iface\n option vlan_tagged_interface 'br-cbw1234abcd.23'\n", "conflict"},
		{"wireless-wds", del, "wireless", "config wifi-iface\n option wds_bridge 'br-cbw1234abcd'\n", "conflict"},
		{"custom", del, "firewall", " option enabled '0'\n", "conflict"},
		{"route", del, "network", "config route\n option interface 'cbw1234abcd'\n", "conflict"},
		{"alias", add, "network", "config interface 'alias'\n option device '@cbw1234abcd'\n", "conflict"},
		{"bridge", add, "network", "config device\n list ports 'br-cbw1234abcd'\n", "conflict"},
		{"other-dhcp", add, "dhcp", "config dhcp 'other'\n option interface 'cbw1234abcd'\n", "conflict"},
		{"other-firewall", del, "firewall", "config forwarding\n option src 'cbw1234abcd'\n", "conflict"},
		{"partial-retained", add, "wireless", ap, "conflict"},
		{"staged", del, "delta/wireless", "wireless.iot.network='cbw1234abcd'\n", "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restore(t)
			write(t, tc.pkg, full[tc.pkg]+"\n"+tc.extra)
			if tc.name == "partial-retained" {
				write(t, "dhcp", base["dhcp"])
			}
			before := map[string]string{}
			for pkg := range full {
				before[pkg] = read(t, pkg)
			}
			run(t, wifiReconcileCode, tc.action, tc.want)
			for pkg, data := range before {
				if read(t, pkg) != data {
					t.Fatalf("changed %s", pkg)
				}
			}
		})
	}
}
