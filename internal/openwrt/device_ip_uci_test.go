package openwrt

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const testIPNetwork = `{"networks":[{"device":"br-lan","gateway":"192.168.1.1","mask":24}],"leases":[],"neighbors":""}`

// 使用临时目录的正式 UCI 和暂存文件. 系统总线, 网络及服务调用保持隔离.
func isolatedDeviceIP(t *testing.T, config string) (*Client, string) {
	t.Helper()
	c, dir := isolatedDeviceHostname(t, config)
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/bin/ucode" && cmd.Args[2] == deviceIPNetworkCode {
			_, err := io.WriteString(cmd.Stdout, testIPNetwork)
			return err
		}
		return run(cmd)
	}
	return c, dir
}

func TestDeviceIPUCILifecycle(t *testing.T) {
	c, dir := isolatedDeviceIP(t, leaseConfig)
	ctx := t.Context()
	first, err := c.DeviceIP(ctx, strings.ToUpper(leaseMAC))
	if err != nil || first.IP != "192.168.1.37" || first.MAC != leaseMAC || len(first.Subnets) != 1 {
		t.Fatal(first, err)
	}
	other, err := c.DeviceIP(ctx, laptopMAC)
	if err != nil || other.IP != "" {
		t.Fatal(other, err)
	}
	save := func(before DeviceIPState, ip string) DeviceIPState {
		t.Helper()
		now, err := c.SetDeviceIP(ctx, before.MAC, before.Revision, ip)
		if err != nil || now.IP != ip || now.MAC != before.MAC || now.Revision == before.Revision {
			t.Fatal(before, now, err)
		}
		return now
	}

	// 另一台设备和同一台设备的主机名变更均独立. 同一绑定的过期请求返回最新配置.
	created := save(other, "192.168.1.24")
	name, err := c.DeviceHostname(ctx, leaseMAC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDeviceHostname(ctx, leaseMAC, name.Revision, "Jupiter"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDeviceIP(ctx, leaseMAC, first.Revision, created.IP); !errors.Is(err, ErrDeviceIPConflict) {
		t.Fatal(err)
	}
	after := save(first, "192.168.1.28")
	current, err := c.SetDeviceIP(ctx, leaseMAC, first.Revision, "")
	if !errors.Is(err, ErrDeviceIPChanged) || current.IP != after.IP || current.Revision != after.Revision {
		t.Fatal(current, err)
	}
	save(current, "")
	save(created, "")
	raw, err := os.ReadFile(dir + "/dhcp")
	if err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{"host 'fixed'", "list mac '02:00:00:00:00:AB'", "name 'Jupiter'", "leasetime '3h'", "dns '1'", "Printer.LAN."} {
		if !strings.Contains(string(raw), keep) {
			t.Fatal(keep, string(raw))
		}
	}
	for _, gone := range []string{laptopMAC, "device-ip-v1", first.IP, created.IP, after.IP} {
		if strings.Contains(string(raw), gone) {
			t.Fatal(gone, string(raw))
		}
	}
}

func TestDeviceIPNative(t *testing.T) {
	c, dir := isolatedDeviceIP(t, "config dnsmasq 'main'\n option domain 'lan'\n")
	ctx, check := t.Context(), nativeDeviceHost(t, dir)
	for _, ipFirst := range []bool{true, false} {
		ip, err := c.DeviceIP(ctx, laptopMAC)
		if err != nil {
			t.Fatal(err)
		}
		name, err := c.DeviceHostname(ctx, laptopMAC)
		if err != nil {
			t.Fatal(err)
		}
		bind := func(value string) {
			t.Helper()
			ip, err = c.SetDeviceIP(ctx, laptopMAC, ip.Revision, value)
			if err != nil {
				t.Fatal(err)
			}
		}
		rename := func(value string) {
			t.Helper()
			name, err = c.SetDeviceHostname(ctx, laptopMAC, name.Revision, value)
			if err != nil {
				t.Fatal(err)
			}
		}
		// 两个编辑器先同时打开. 每次重新调用系统脚本, 覆盖重启, 服务重载和两种清理顺序.
		if ipFirst {
			bind("192.168.1.29")
			check("dhcp-host=" + laptopMAC + ",192.168.1.29")
			rename("Office")
		} else {
			rename("Office")
			bind("192.168.1.29")
		}
		for range 2 {
			check("dhcp-host=" + laptopMAC + ",192.168.1.29,Office")
		}
		bind("192.168.1.30")
		check("dhcp-host=" + laptopMAC + ",192.168.1.30,Office")
		if ipFirst {
			bind("")
			check("dhcp-host=" + laptopMAC + ",Office")
			rename("")
		} else {
			rename("")
			check("dhcp-host=" + laptopMAC + ",192.168.1.30")
			bind("")
		}
		check("")
		if raw, err := os.ReadFile(dir + "/dhcp"); err != nil || strings.Contains(string(raw), laptopMAC) {
			t.Fatal(string(raw), err)
		}
	}
}
