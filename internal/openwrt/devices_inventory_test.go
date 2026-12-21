package openwrt

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"testing"
)

func TestDeviceInventory(t *testing.T) {
	c := testClient(t)
	out := `{
		"ports":{"ap0":{"wireless":true}},
		"stations":[{"mac":"02:00:00:00:00:01","dev":"ap0"},{"mac":"02:00:00:00:00:02","dev":"ap0"}],
		"hints":{"02:00:00:00:00:01":"Office","02:00:00:00:00:03":"old-client"},
		"leases":[
			{"mac":"02:00:00:00:00:01","name":"laptop","ip":"192.168.1.11"},
			{"mac":"02:00:00:00:00:02","name":"PHONE"},
			{"mac":"02:00:00:00:00:04","name":"lease-only"}
		],
		"blocks":[{"mac":"02:00:00:00:00:01"}],
		"limits":[{"mac":"02:00:00:00:00:06","upload":200,"download":400}],
		"settings":{
			"02:00:00:00:00:01":{"hostname":"Office","ip":"192.168.1.12"},
			"02:00:00:00:00:02":{"hostname":"phone"},
			"02:00:00:00:00:05":{"ip":"192.168.1.55"},
			"02:00:00:00:00:07":{"ip":"bad-ip"},
			"ff:ff:ff:ff:ff:ff":{"hostname":"invalid"}
		}
	}`
	calls := 0
	c.run = func(cmd *exec.Cmd) error {
		calls++
		if cmd.Args[2] != deviceInventoryCode {
			t.Fatal("unexpected device query")
		}
		_, err := io.WriteString(cmd.Stdout, out)
		return err
	}
	got, err := c.DeviceInventory(t.Context())
	if err != nil || calls != 1 || got.ConfigError || len(got.Online) != 2 || len(got.Configured) != 5 {
		t.Fatalf("inventory=%+v calls=%d err=%v", got, calls, err)
	}
	first, second := got.Online[0], got.Online[1]
	if first.Hostname != "Office" || first.AutoHostname() != "laptop" || first.FixedIP != "192.168.1.12" ||
		!reflect.DeepEqual(first.Addresses, []string{"192.168.1.11"}) || second.Hostname != "phone" || second.AutoHostname() != "" {
		t.Fatal("online", got.Online)
	}
	for _, d := range got.Configured {
		if d.Connection != "unknown" || len(d.Addresses) != 0 || d.AutoHostname() != "" || d.LastSeen != 0 {
			t.Fatal("configured", d)
		}
	}
	if !got.Configured[0].Blocked || got.Configured[0].ConfigError || got.Configured[3].LimitUpload != 200 ||
		got.Configured[3].LimitDownload != 400 || !got.Configured[4].ConfigError {
		t.Fatal(got.Configured)
	}
	for _, out = range []string{
		`{"ports":{"lo":{}}}`,
		`{"ports":{"lo":{}},"settings":{},"blocks":null,"limits":[]}`,
		`{"ports":{"lo":{}},"settings":{},"blocks":[],"limits":[{"mac":"02:00:00:00:00:01","upload":0,"download":0}]}`,
	} {
		if list, err := c.DeviceInventory(t.Context()); err != nil || !list.ConfigError {
			t.Fatal(list, err)
		}
	}
	out = "{}"
	if _, err := c.DeviceInventory(t.Context()); !errors.Is(err, errResponse) {
		t.Fatal(err)
	}
}

func TestDeviceInventoryUCI(t *testing.T) {
	c, dir := isolatedDeviceList(t, leaseConfig+`
config host
    option mac '02:00:00:00:00:AC'
    option name 'Printer'
config host
    option mac '02:00:00:00:00:ad'
    option ip '192.168.1.75'
`)
	ctx := t.Context()
	// 缺少无线或限速配置时, 仍可管理 DHCP 记录.
	base, err := c.DeviceInventory(ctx)
	if err != nil || base.ConfigError || len(base.Configured) != 3 || base.Configured[0].Hostname != "Work.local" ||
		base.Configured[1].Hostname != "Printer" || base.Configured[2].FixedIP != "192.168.1.75" {
		t.Fatal(base, err)
	}
	for path, config := range map[string]string{
		"capybara": `
config device_limit
    option mac '02:00:00:00:00:ae'
    option upload '0'
    option download '100'
`,
		"wireless": `
config capybara_blocks 'capybara_device_blocks'
    list mac '02:00:00:00:00:ab'
    list mac '02:00:00:00:00:af'
    option note_0200000000af 'guest'
config wifi-iface
    option macfilter 'deny'
    list maclist '02:00:00:00:00:01'
`,
	} {
		if err := os.WriteFile(dir+"/"+path, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := c.DeviceInventory(ctx)
	base.Configured[0].Blocked = true
	if err != nil || got.ConfigError || len(got.Configured) != 5 || !reflect.DeepEqual(got.Configured[:3], base.Configured) ||
		got.Configured[3].MAC != "02:00:00:00:00:ae" || got.Configured[3].LimitDownload != 100 ||
		got.Configured[4].MAC != "02:00:00:00:00:af" || !got.Configured[4].Blocked {
		t.Fatal(got, err)
	}
	online, err := c.Devices(ctx)
	if err != nil || len(online) != 1 || online[0].MAC != leaseMAC || online[0].AutoHostname() != "Mac.lan" ||
		!reflect.DeepEqual(got.Online, online) {
		t.Fatal(online, got.Online, err)
	}
}

func TestDeviceInventoryUCIZone(t *testing.T) {
	c, dir := isolatedDeviceList(t, leaseConfig)
	// 暂存的时区独立于已提交的地区名, 精简系统可能只有 POSIX 规则.
	if err := os.WriteFile(dir+"/delta/system", []byte("system.device.zonename='Asia/Shanghai'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ config, want string }{
		{"config system 'device'\n option zonename 'America/New York'\n", "America/New_York"},
		{"config system 'device'\n option timezone 'CST-8'\n", ""},
		{"config system 'device'\n list zonename 'UTC'\n", ""},
		{"bad file", ""},
	} {
		if err := os.WriteFile(dir+"/system", []byte(tc.config), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := c.DeviceInventory(t.Context())
		if err != nil || got.Zone != tc.want || got.ConfigError || len(got.Configured) != 1 || len(got.Online) != 1 {
			t.Fatalf("config %q: %+v, %v", tc.config, got, err)
		}
	}
}

func TestDeviceInventoryUCIProtection(t *testing.T) {
	c, _ := isolatedDeviceList(t, leaseConfig+`
config host
    option mac '02:00:00:00:00:*'
    option name 'Wildcard'
config host
    list mac '02:00:00:00:01:ab'
    list mac '02:00:00:00:01:ac'
    option name 'Shared'
config host
    option mac '02:00:00:00:02:ab'
    option name 'Separate'
`)
	got, err := c.DeviceInventory(t.Context())
	if err != nil || got.ConfigError || len(got.Configured) != 4 || !got.Configured[0].ConfigError ||
		!got.Configured[1].ConfigError || !got.Configured[2].ConfigError || got.Configured[3].ConfigError {
		t.Fatal(got, err)
	}
	for path, config := range map[string]string{
		"delta/dhcp": "dhcp.fixed.name='staged'\n",
		"dhcp":       "bad file",
		"wireless":   "config capybara_blocks 'capybara_device_blocks'\n option mac 'not-list'\n",
		"capybara":   "config device_limit\n option upload '100'\n",
	} {
		t.Run(path, func(t *testing.T) {
			c, dir := isolatedDeviceList(t, leaseConfig)
			if err := os.WriteFile(dir+"/"+path, []byte(config), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := c.DeviceInventory(t.Context())
			if err != nil || !got.ConfigError || len(got.Online) != 1 {
				t.Fatal(got, err)
			}
		})
	}
}
