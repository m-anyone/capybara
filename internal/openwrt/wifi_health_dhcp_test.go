package openwrt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	healthDHCPName = "cbw1234abcd"
	healthDHCPIP   = "192.168.240.1"
	healthDHCPPool = "dhcp-range=set:cbw1234abcd,192.168.240.100,192.168.240.249,255.255.255.0,12h\n"
)

func healthDHCPClient(t *testing.T, files map[string]string) *Client {
	t.Helper()
	c := testClient(t)
	c.wifiRoot = t.TempDir()
	if err := os.MkdirAll(c.wifiRoot+"/var/etc", 0700); err != nil {
		t.Fatal(err)
	}
	for id, data := range files {
		if err := os.WriteFile(c.wifiRoot+"/var/etc/dnsmasq.conf."+id, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestWiFiHealthDHCP(t *testing.T) {
	const other = "dhcp-range=set:lan,192.168.1.100,192.168.1.249,255.255.255.0,12h\n"
	for _, tc := range []struct{ name, config, extra, want string }{
		{"active", healthDHCPPool, "", "pass"},
		{"second instance", other, "interface=br-cbw*\n" + healthDHCPPool, "pass"},
		{"missing after reload", other, "", "fail"},
		{"commented", "#" + healthDHCPPool, "", "fail"},
		{"wrong interface", strings.Replace(healthDHCPPool, healthDHCPName, "cbw1234abce", 1), "", "fail"},
		{"stale subnet", strings.ReplaceAll(healthDHCPPool, ".240.", ".241."), "", "fail"},
		{"stale endpoint", strings.Replace(healthDHCPPool, ".249,", ".250,", 1), "", "fail"},
		{"excluded", "except-interface=br-cbw1234abcd\n" + healthDHCPPool, "", "fail"},
		{"no DHCP", healthDHCPPool + "no-dhcp-interface=br-cbw1234abcd\n", "", "fail"},
		{"restricted", "interface=br-lan\n" + healthDHCPPool, "", "fail"},
		{"multiple bindings", "interface=br-lan\ninterface=br-cbw1234abcd\n" + healthDHCPPool, "", "pass"},
		{"duplicate", healthDHCPPool, healthDHCPPool, "unknown"},
		{"oversized", healthDHCPPool + strings.Repeat("x", 256<<10), "", "unknown"},
		{"missing file", "", "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"stale": healthDHCPPool}
			report := wifiDHCPPools{State: "check", IDs: []string{"main"}, Start: 100, Count: 150}
			if tc.config != "" {
				files["main"] = "secret-value\n" + tc.config
			}
			if tc.extra != "" {
				files["guest"] = tc.extra
				report.IDs = append(report.IDs, "guest")
			}
			c := healthDHCPClient(t, files)
			c.run = func(cmd *exec.Cmd) error {
				var name string
				if !slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", wifiHealthDHCPCode}) ||
					json.NewDecoder(cmd.Stdin).Decode(&name) != nil || name != healthDHCPName {
					t.Fatal("unexpected DHCP query")
				}
				return json.NewEncoder(cmd.Stdout).Encode(report)
			}
			got := c.wifiHealthDHCP(t.Context(), healthDHCPName, healthDHCPIP)
			if got.Key != "dhcp" || got.Status != tc.want || got.Detail == "" ||
				strings.Contains(got.Detail, "secret-value") || tc.want == "pass" && !strings.Contains(got.Detail, ".249") {
				t.Fatalf("want %q, got %+v", tc.want, got)
			}
		})
	}
}

func TestWiFiHealthDHCPScope(t *testing.T) {
	c := healthDHCPClient(t, map[string]string{"stale": healthDHCPPool})
	if got := c.wifiHealthDHCP(t.Context(), "lan", healthDHCPIP); got.Status != "unknown" {
		t.Fatalf("unexpected shared LAN result: %+v", got)
	}
	dir := c.wifiRoot + "/var/etc/"
	if err := os.Symlink(dir+"dnsmasq.conf.stale", dir+"dnsmasq.conf.main"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"main", "../../dnsmasq.conf.stale"} {
		c.run = func(cmd *exec.Cmd) error {
			return json.NewEncoder(cmd.Stdout).Encode(wifiDHCPPools{State: "check", IDs: []string{id}, Start: 100, Count: 150})
		}
		if got := c.wifiHealthDHCP(t.Context(), healthDHCPName, healthDHCPIP); got.Status != "unknown" {
			t.Fatalf("unexpected nonstandard path result: %+v", got)
		}
	}
}

// 仅从临时目录读取已提交的 UCI 和各实例的运行配置, 模拟 procd 选择实例.
func TestWiFiHealthDHCPUCI(t *testing.T) {
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	const config = "config dnsmasq 'main'\nconfig dhcp 'pool'\n option interface 'cbw1234abcd'\n"
	const fakeBus = `
let main = {running:true, pid:42, command:["/usr/sbin/dnsmasq", "-C", "/var/etc/dnsmasq.conf.main", "-k"]};
let services = {main};
let testBus = {
    call: function(obj, method, args) {
        if (obj !== "service" || method !== "list" || args.name !== "dnsmasq") die("unexpected service");
        return {dnsmasq:{instances:services}};
    },
    error: function() { return null; }
};
`
	for _, tc := range []struct{ name, uci, modify, want string }{
		{"defaults", "", "", "pass"},
		{"other WiFi", " option interface 'cbw1234abce'", "", "fail"},
		{"disabled", " option ignore '1'", "", "fail"},
		{"DHCPv4 off", " option dhcpv4 'disabled'", "", "fail"},
		{"static", " option dynamicdhcpv4 '0'", "", "fail"},
		{"override", " option dynamicdhcp '0'\n option dynamicdhcpv4 '1'", "", "pass"},
		{"wrong range", " option start '80'", "", "fail"},
		{"other instance", " option instance 'other'", "", "fail"},
		{"stopped", "", "main.running = false;", "fail"},
		{"custom file", "", `main.command[2] = "/tmp/custom";`, "unknown"},
		{"odhcpd", "config odhcpd 'odhcpd'\n option maindhcp '1'", "", "unknown"},
		{"tag filter", " list tag 'trusted'", "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := healthDHCPClient(t, map[string]string{"main": healthDHCPPool})
			dir := c.wifiRoot
			for _, name := range []string{"delta", "overlay"} {
				if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(dir+"/dhcp", []byte(config+tc.uci+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			isolate := strings.NewReplacer("/etc/config/", dir+"/", "/etc/init.d/", dir+"/",
				`require("uci").cursor()`, fmt.Sprintf(`require("uci").cursor(%q,%q,%q)`, dir, dir+"/delta", dir+"/overlay"),
				`require("ubus").connect(null, 1)`, "testBus")
			c.run = func(cmd *exec.Cmd) error {
				if !slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", wifiHealthDHCPCode}) {
					t.Fatal("unexpected command")
				}
				body := isolate.Replace(cmd.Args[2])
				if strings.Contains(body, `"/etc/`) || strings.Contains(body, "cursor()") || strings.Contains(body, `require("ubus")`) {
					t.Fatal("unisolated DHCP script")
				}
				var stderr bytes.Buffer
				cmd.Path, cmd.Args[2], cmd.Stderr = bin, fakeBus+tc.modify+"\n"+body, &stderr
				if err := cmd.Run(); err != nil {
					t.Fatalf("ucode: %v %s", err, stderr.String())
				}
				return nil
			}
			got := c.wifiHealthDHCP(t.Context(), healthDHCPName, healthDHCPIP)
			if got.Status != tc.want {
				t.Fatalf("want %q, got %+v", tc.want, got)
			}
		})
	}
}
