package openwrt

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const (
	leaseMAC    = "02:00:00:00:00:ab"
	leaseConfig = `
config dnsmasq 'main'
    option domain 'Lan'
config host 'fixed'
    list mac '02:00:00:00:00:AB'
    option name 'Work.local'
    option ip '192.168.1.37'
    option leasetime '3h'
    option dns '1'
config domain 'mapping'
    option name 'Printer.LAN.'
    option ip '192.168.1.42'
config hostrecord
    list name 'media'
    list name 'server'
config cname
    option cname 'alias.lan'
`
)

// 正式和暂存的 UCI, hosts, 内核名称和恢复记录都使用临时目录. 服务命令由测试接管.
func isolatedDeviceHostname(t *testing.T, config string) (*Client, string) {
	t.Helper()
	c, dir, _ := isolatedHostnameUCI(t)
	if err := os.WriteFile(dir+"/dhcp", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/hosts", []byte("192.168.1.11 nas storage.lan # comment\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == dnsmasqService && len(cmd.Args) == 2 && (cmd.Args[1] == "reload" || cmd.Args[1] == "running") {
			return nil
		}
		if cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 || cmd.Args[1] != "-e" {
			t.Fatal("unexpected command", cmd.Path)
		}
		cmd.Args[2] = strings.ReplaceAll(cmd.Args[2], "/etc/hosts", dir+"/hosts")
		return run(cmd)
	}
	return c, dir
}

func TestDeviceHostnameUCILifecycle(t *testing.T) {
	c, dir := isolatedDeviceHostname(t, leaseConfig)
	ctx := t.Context()
	first, err := c.DeviceHostname(ctx, leaseMAC)
	if err != nil || first.Hostname != "Work.local" {
		t.Fatal(first, err)
	}
	other := "02:00:00:00:00:cc"
	initial, err := c.DeviceHostname(ctx, other)
	if err != nil || initial.Hostname != "" {
		t.Fatal(initial, err)
	}
	save := func(before DeviceHostnameState, name string) DeviceHostnameState {
		t.Helper()
		now, err := c.SetDeviceHostname(ctx, before.MAC, before.Revision, name)
		if err != nil || now.Hostname != name || now.MAC != before.MAC || now.Revision == before.Revision {
			t.Fatal(before, now, err)
		}
		return now
	}
	// 两个页面分别编辑同一设备, 中途还新增了另一台设备. 重新确认后保留既有租约的地址和选项.
	created := save(initial, "Jupiter")
	updated := save(first, "Office")
	stale, err := c.SetDeviceHostname(ctx, leaseMAC, first.Revision, "stale")
	if !errors.Is(err, ErrHostnameChanged) || stale != updated {
		t.Fatal(stale, err)
	}
	// 两类记录共用名称检查. 反向新增 DNS 映射也应识别已使用的本地域名.
	if err := c.SetHosts(ctx, HostsRevision(nil), []Host{{Name: "JUPITER.lan", IP: "192.168.1.23"}}); !errors.Is(err, ErrHostConflict) {
		t.Fatal(err)
	}
	save(stale, "")
	if got := save(save(created, "Mars"), ""); got != initial {
		t.Fatal(got)
	}
	data, err := os.ReadFile(dir + "/dhcp")
	if err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{"host 'fixed'", "list mac '02:00:00:00:00:AB'", "ip '192.168.1.37'", "leasetime '3h'", "dns '1'", "Printer.LAN."} {
		if !strings.Contains(string(data), keep) {
			t.Fatal("missing", keep, string(data))
		}
	}
	if strings.Contains(string(data), "Office") || strings.Contains(string(data), other) || strings.Contains(string(data), "device-hostname-v1") {
		t.Fatal(string(data))
	}
}

func TestDeviceHostnameUCIProtection(t *testing.T) {
	c, dir := isolatedDeviceHostname(t, leaseConfig)
	ctx := t.Context()
	snapshot, err := c.DeviceHostname(ctx, "02:00:00:00:00:bc")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"printer", "SERVER", "Alias", "storage", "NAS", "Original"} {
		if _, err := c.SetDeviceHostname(ctx, snapshot.MAC, snapshot.Revision, name); !errors.Is(err, ErrHostConflict) {
			t.Fatal(name, err)
		}
	}
	if err := os.WriteFile(dir+"/delta/dhcp", []byte("dhcp.fixed.name='staged'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDeviceHostname(ctx, snapshot.MAC, snapshot.Revision, "Mars"); !errors.Is(err, ErrHostsPending) {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dir + "/dhcp"); err != nil || string(data) != leaseConfig {
		t.Fatal(string(data), err)
	}
}

func TestDeviceHostnameUCIAmbiguous(t *testing.T) {
	for _, option := range []string{
		"list mac '02:00:00:00:00:ab'\n list mac '02:00:00:00:00:ac'",
		"option mac '02:00:00:00:00:ab 02:00:00:00:00:ac'",
		"option mac '02:00:00:00:00:ab'\nconfig host\n option mac '02:00:00:00:00:AB'",
		"option mac '02:00:00:00:00:*'",
		"option mac '02:00:00:00:00:ab'\n option enable '0'",
		"option mac '02:00:00:00:00:ab'\n option instance 'custom'",
	} {
		c, _ := isolatedDeviceHostname(t, "config host\n "+option+"\n")
		if _, err := c.DeviceHostname(t.Context(), leaseMAC); !errors.Is(err, ErrDeviceHostnameUnsupported) {
			t.Fatal(option, err)
		}
	}
}

func TestDeviceHostnameUCIAdopted(t *testing.T) {
	// 提交前用户已经为托管段设置了固定地址. 脚本再次核对归属, 回滚也只能更新名称.
	c, dir := isolatedDeviceHostname(t, `
config host
    option mac '02:00:00:00:00:ab'
    option name 'Office'
    option capybara 'device-hostname-v1'
    option ip '192.168.1.42'
`)
	var reply struct {
		State  string
		Record deviceNameRecord
	}
	req := map[string]any{"mac": leaseMAC, "expected": deviceNameRecord{"managed", "Office"}, "next": deviceNameRecord{"absent", ""}}
	ctx := t.Context()
	if err := c.runUCIScript(ctx, deviceHostnameCode, req, &reply); err != nil || reply.State != "changed" || reply.Record != (deviceNameRecord{"existing", "Office"}) {
		t.Fatal(reply, err)
	}
	if _, err := c.SetDeviceHostname(ctx, leaseMAC, reply.Record.state(leaseMAC).Revision, ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dir + "/dhcp")
	if err != nil || !strings.Contains(string(data), "192.168.1.42") || strings.Contains(string(data), "Office") {
		t.Fatal(string(data), err)
	}
}

func isolatedDeviceList(t *testing.T, config string) (*Client, string) {
	t.Helper()
	const bus = `{
    list: function() { return ["hostapd.ap0"]; },
    call: function(obj, method) {
        if (method == "getNetworkDevices") return {ap0:{wireless:true}};
        if (method == "dump") return {interface:[]};
        if (method == "get_clients") return {clients:{"02:00:00:00:00:AB":{assoc:true}}};
        if (method == "getHostHints") return {"02:00:00:00:00:AB":{name:"Mac.lan"}};
        if (method == "getDHCPLeases") return {dhcp_leases:[{macaddr:"02:00:00:00:00:ab",hostname:"Mac",ipaddr:"192.168.1.71"}]};
        return {};
    }
}`
	c, dir := isolatedDeviceIP(t, config)
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" && (cmd.Args[2] == devicesCode || cmd.Args[2] == deviceInventoryCode) {
			script := strings.NewReplacer(
				`require("ubus").connect(null, 1)`, bus,
				`fs.popen("/sbin/ip -4 neigh show; /sbin/ip -6 neigh show", "r")`, "null",
			).Replace(cmd.Args[2])
			if strings.Contains(script, "fs.popen") || strings.Contains(script, `require("ubus")`) {
				t.Fatal("unisolated device data")
			}
			cmd.Args[2] = script
		}
		return run(cmd)
	}
	return c, dir
}

func TestDeviceHostnameUCIList(t *testing.T) {
	// 保留旧的反向查询和租约名称. 设备列表应立即显示正式配置, 清空后按原来的顺序回退.
	c, _ := isolatedDeviceList(t, "config dnsmasq 'main'\nconfig host\n list mac '"+leaseMAC+"'\n option ip '192.168.1.72'\n")
	ctx := t.Context()
	state, err := c.DeviceHostname(ctx, leaseMAC)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Jupiter", ""} {
		state, err = c.SetDeviceHostname(ctx, leaseMAC, state.Revision, name)
		if err != nil {
			t.Fatal(err)
		}
		want := name
		if want == "" {
			want = "Mac.lan"
		}
		if devices, err := c.Devices(ctx); err != nil || len(devices) != 1 || devices[0].Hostname != want || devices[0].AutoHostname() != "Mac.lan" ||
			devices[0].FixedIP != "192.168.1.72" || len(devices[0].Addresses) != 1 || devices[0].Addresses[0] != "192.168.1.71" {
			t.Fatal(want, devices, err)
		}
	}
}

func TestDeviceHostnameUCIRollback(t *testing.T) {
	c, dir := isolatedDeviceHostname(t, leaseConfig)
	run, reloads := c.run, 0
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == dnsmasqService && cmd.Args[1] == "reload" {
			reloads++
			if reloads == 1 {
				// 模拟重载时管理员修改了同一台设备的租期. 回滚只恢复原名称.
				data, err := os.ReadFile(dir + "/dhcp")
				if err != nil || !strings.Contains(string(data), "Jupiter") {
					t.Fatal(string(data), err)
				}
				edited := strings.Replace(string(data), "3h", "7h", 1)
				if err := os.WriteFile(dir+"/dhcp", []byte(edited), 0600); err != nil {
					t.Fatal(err)
				}
				return errUnavailable
			}
		}
		return run(cmd)
	}
	ctx := t.Context()
	before, err := c.DeviceHostname(ctx, leaseMAC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDeviceHostname(ctx, leaseMAC, before.Revision, "Jupiter"); !errors.Is(err, errUnavailable) || reloads != 2 {
		t.Fatal(reloads, err)
	}
	if after, err := c.DeviceHostname(ctx, leaseMAC); err != nil || after != before {
		t.Fatal(after, err)
	}
	if data, err := os.ReadFile(dir + "/dhcp"); err != nil || !strings.Contains(string(data), "leasetime '7h'") {
		t.Fatal(string(data), err)
	}
}
