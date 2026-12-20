package openwrt

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLimitNativeLockOrder(t *testing.T) {
	s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}}
	c := s.client(t)
	wifiWrites <- struct{}{}
	defer func() { <-wifiWrites }()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if err := c.SetDeviceLimit(ctx, DeviceLimit{MAC: limitedMAC}, DeviceLimit{MAC: limitedMAC, Upload: 100}); err != context.DeadlineExceeded {
		t.Fatal("wifi update bypass", err)
	}
	path := filepath.Join(c.limitRoot, limitLock)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("file lock taken before WiFi lock")
	}
	if err := os.Symlink(filepath.Join(c.limitRoot, "other"), path); err != nil {
		t.Fatal(err)
	}
	if lock, err := c.lockLimitEvents(t.Context()); err == nil {
		lock.Close()
		t.Fatal("followed symlink")
	}
}

func TestLimitNativeLifecycle(t *testing.T) {
	s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}}
	c := s.client(t)
	ctx := t.Context()
	if err := c.RefreshDeviceLimits(ctx); err != nil || s.include || c.hasLimitHooks() {
		t.Fatal("fresh setup", err)
	}
	clear := DeviceLimit{MAC: limitedMAC}
	row := DeviceLimit{MAC: limitedMAC, Upload: 800}
	for _, fail := range []string{"include", "uci", "apply"} {
		s.fail = fail
		s.apply = 0
		if c.SetDeviceLimit(ctx, clear, row) == nil || c.hasLimitHooks() || s.include || len(s.rows) > 0 {
			t.Fatal("failed first edit", fail)
		}
	}
	s.fail = ""
	s.rows = []DeviceLimit{row}
	if err := c.RefreshDeviceLimits(ctx); err != nil || !s.include || !c.hasLimitHooks() {
		t.Fatal("migration", err)
	}
	s.include = false
	if status, err := c.DeviceLimits(ctx); err != nil || status.Active {
		t.Fatal("reported active without firewall include", err)
	}
	if err := c.RefreshDeviceLimits(ctx); err != nil || !s.include {
		t.Fatal("include repair", err)
	}
	for _, name := range []string{LimitKeepPath, LimitHookPath} {
		data, err := os.ReadFile(filepath.Join(c.limitRoot, name))
		if err != nil || !ValidLimitAsset(name, data) || ValidLimitAsset(name, append(data, '#')) || ValidLimitAsset("/etc/other", data) {
			t.Fatal("asset", name, err)
		}
	}
	if err := c.SetDeviceLimit(ctx, row, clear); err != nil || c.hasLimitHooks() || s.include {
		t.Fatal("last removal", err)
	}
	path := filepath.Join(c.limitRoot, LimitHookPath)
	if err := os.WriteFile(path, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.SetDeviceLimit(ctx, clear, row); err != ErrLimitUnavailable || s.include || len(s.rows) > 0 {
		t.Fatal("foreign file", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "custom" {
		t.Fatal("foreign overwrite")
	}
	lock, err := c.lockLimitEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	canceled, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	if c.SetDeviceLimit(canceled, clear, row) != context.DeadlineExceeded {
		t.Fatal("event lock bypassed")
	}
}

// 临时 UCI 配置与虚拟网卡. 所有 nft 和 ubus 调用使用隔离替身, 实际的 ucode 与 shell 运行整份脚本.
func TestLimitNativeUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	root := t.TempDir()
	dir := root + "/etc/config"
	write := func(name, body string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("delta/empty", "")
	write("overlay/empty", "")
	write("firewall", "config zone 'outside'\n option name 'wan'\n list network 'outside'\n")
	write("capybara", "config device_limit\n option mac '02:00:00:00:00:01'\n option upload '120'\n option download '700'\n")
	write("sys/br-lan/flags", "0x1003\n")
	write("sys/br-lan/type", "1\n")
	write("sys/eth0/flags", "0x1003\n")
	write("sys/eth0/type", "1\n")
	replace := strings.NewReplacer(
		"uci.cursor()", fmt.Sprintf("uci.cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay"),
		"/etc/config/", dir+"/",
		"/sys/class/net/", dir+"/sys/",
		limitLock, dir+"/lock",
		`require("ubus").connect(null, 1)`, `{call:function() {return {interface:[
    {interface:"lan",up:true,device:"br-lan",proto:"static"},
    {interface:"outside",up:true,device:"eth0",proto:"static"}
   ]};}}`,
		"/usr/sbin/nft -n list table netdev capybara_limits", "cat "+dir+"/table",
		"/usr/sbin/nft list tables netdev", "true",
		"/usr/sbin/nft -f -", "cat > "+dir+"/input",
		"logger -t capybara-limits 'Failed to apply device limits'", "exit 2",
	)
	client := New()
	client.limitRoot = root
	client.run = func(cmd *exec.Cmd) error {
		if cmd.Args[2] != limitIncludeCode && cmd.Args[2] != limitNetworkCode && cmd.Args[2] != limitRegisteredCode {
			t.Fatal("unexpected command")
		}
		cmd.Args[2] = replace.Replace(cmd.Args[2])
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	undo, err := client.ensureLimitHooks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		data, err := os.ReadFile(dir + "/firewall")
		if err != nil || !strings.Contains(string(data), "outside") || strings.Contains(string(data), LimitHookPath) != want {
			t.Fatalf("include: %v %s", err, data)
		}
	}
	check(true)
	if net, err := client.limitNetwork(t.Context()); err != nil || !net.Registered || len(net.Devices) != 1 || net.Devices[0] != "br-lan" {
		t.Fatal("network and hook status", net, err)
	}
	if _, err := client.ensureLimitHooks(t.Context()); err != nil {
		t.Fatal(err)
	}
	script := replace.Replace(limitHook)
	if strings.Contains(script, "/usr/sbin/nft") || strings.Contains(strings.ReplaceAll(script, dir+"/", ""), "/etc/config/") || strings.Contains(script, "/usr/bin/capybara") {
		t.Fatal("unsafe test")
	}
	run := func(success bool) {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", script).CombinedOutput()
		if (err == nil) != success {
			t.Fatalf("hook: %v %s", err, out)
		}
	}
	run(true)
	nft, err := os.ReadFile(dir + "/input")
	if err != nil || !strings.Contains(string(nft), `hook ingress device "br-lan"`) || strings.Contains(string(nft), "eth0") || !strings.Contains(string(nft), "87500 bytes/second") {
		t.Fatalf("hook output: %v %s", err, nft)
	}
	expected, err := New().makeLimitRules(t.Context(), []DeviceLimit{{MAC: limitedMAC, Upload: 120, Download: 700}}, []string{"br-lan"})
	if err != nil || string(nft) != expected.Script {
		t.Fatalf("different rules on save and hotplug: %v", err)
	}
	write("table", string(nft))
	write("input", "unchanged")
	run(true)
	write("table", "table netdev capybara_limits { chain custom {} }")
	run(false)
	write("capybara", "config device_limit\n option mac 'not-a-device'\n option upload '120'\n option download '700'\n")
	write("table", string(nft))
	run(false)
	data, err := os.ReadFile(dir + "/input")
	if err != nil || string(data) != "unchanged" {
		t.Fatal("unexpected nft transactions")
	}
	undo()
	check(false)
	const foreign = "config include 'capybara_limits'\n option path '/etc/my-firewall'\n"
	write("firewall", foreign)
	if _, err := client.ensureLimitHooks(t.Context()); err == nil || client.hasLimitHooks() {
		t.Fatal("overwrote custom firewall include")
	}
	if body, err := os.ReadFile(dir + "/firewall"); err != nil || string(body) != foreign {
		t.Fatal("foreign include changed", err)
	}
}
