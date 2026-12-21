package openwrt

import (
	"os"
	"strings"
	"testing"
)

func TestDeviceInventoryUCICleanup(t *testing.T) {
	const existing = "config host 'fixed'\n list mac '" + laptopMAC + "'\n option leasetime '3h'\n option dns '1'\n"
	for _, tc := range []struct {
		name, host string
		ipFirst    bool
	}{
		{"managed-name", "", false},
		{"managed-ip", "", true},
		{"existing", existing, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, dir := isolatedDeviceList(t, "config dnsmasq 'main'\n"+tc.host)
			ctx := t.Context()
			setName := func(value string) {
				t.Helper()
				state, err := c.DeviceHostname(ctx, laptopMAC)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := c.SetDeviceHostname(ctx, laptopMAC, state.Revision, value); err != nil {
					t.Fatal(err)
				}
			}
			setIP := func(value string) {
				t.Helper()
				state, err := c.DeviceIP(ctx, laptopMAC)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := c.SetDeviceIP(ctx, laptopMAC, state.Revision, value); err != nil {
					t.Fatal(err)
				}
			}
			check := func(name, ip string) {
				t.Helper()
				got, err := c.DeviceInventory(ctx)
				if err != nil || got.ConfigError || len(got.Online) != 1 || got.Online[0].MAC != leaseMAC {
					t.Fatal(got, err)
				}
				if name == "" && ip == "" {
					if len(got.Configured) != 0 {
						t.Fatal(got.Configured)
					}
				} else if len(got.Configured) != 1 || got.Configured[0].MAC != laptopMAC ||
					got.Configured[0].ConfigError || got.Configured[0].Hostname != name || got.Configured[0].FixedIP != ip {
					t.Fatal(got.Configured)
				}
			}

			const name, ip = "Laptop", "192.168.1.29"
			if tc.ipFirst {
				setIP(ip)
				setName(name)
			} else {
				setName(name)
				setIP(ip)
			}
			// 模拟清理任务按顺序清空离线设备的名称和 IP, 每步重新读取正式配置.
			check(name, ip)
			setName("")
			check("", ip)
			setIP("")
			check("", "")
			data, err := os.ReadFile(dir + "/dhcp")
			if err != nil {
				t.Fatal(err)
			}
			if tc.host == "" {
				if strings.Contains(string(data), "config host") {
					t.Fatal(string(data))
				}
				return
			}
			for _, keep := range []string{"host 'fixed'", "list mac '" + laptopMAC + "'", "leasetime '3h'", "dns '1'"} {
				if !strings.Contains(string(data), keep) {
					t.Fatal("missing", keep, string(data))
				}
			}
		})
	}
}
