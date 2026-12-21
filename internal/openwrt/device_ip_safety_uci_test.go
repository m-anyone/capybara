package openwrt

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestDeviceIPUCIConflict(t *testing.T) {
	for _, option := range []string{
		"option ip 'ignore'", "option match_tag 'custom'", "option instance 'other'", "option enable '0'",
		"list mac '02:00:00:00:00:cc'", "config host\n option mac '02:00:00:00:00:*'",
		"config host\n list mac '02:00:00:00:00:AB'",
	} {
		c, _ := isolatedDeviceIP(t, "config host\n list mac '"+leaseMAC+"'\n "+option+"\n")
		if _, err := c.DeviceIP(t.Context(), leaseMAC); !errors.Is(err, ErrDeviceIPUnsupported) {
			t.Fatal(option, err)
		}
	}
	c, dir := isolatedDeviceIP(t, leaseConfig)
	state, err := c.DeviceIP(t.Context(), leaseMAC)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/delta/dhcp", []byte("dhcp.fixed.ip='192.168.1.54'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDeviceIP(t.Context(), leaseMAC, state.Revision, "192.168.1.42"); !errors.Is(err, ErrHostsPending) {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(dir + "/dhcp"); err != nil || string(raw) != leaseConfig {
		t.Fatal(err, string(raw))
	}
}

func TestDeviceIPUCIRollback(t *testing.T) {
	for _, externalIP := range []bool{false, true} {
		c, dir := isolatedDeviceIP(t, leaseConfig)
		ctx := t.Context()
		first, err := c.DeviceIP(ctx, leaseMAC)
		if err != nil {
			t.Fatal(err)
		}
		run, reloads := c.run, 0
		c.run = func(cmd *exec.Cmd) error {
			if cmd.Path == dnsmasqService && cmd.Args[1] == "reload" {
				reloads++
				if reloads == 1 {
					// 模拟 dnsmasq 应用失败前, 管理员已编辑同一条租约.
					raw, err := os.ReadFile(dir + "/dhcp")
					if err != nil || !strings.Contains(string(raw), "192.168.1.56") {
						t.Fatal(string(raw), err)
					}
					edit := strings.Replace(string(raw), "3h", "7h", 1)
					if externalIP {
						edit = strings.Replace(edit, "192.168.1.56", "192.168.1.57", 1)
					}
					if err := os.WriteFile(dir+"/dhcp", []byte(edit), 0600); err != nil {
						t.Fatal(err)
					}
					return errUnavailable
				}
			}
			return run(cmd)
		}
		saved, err := c.SetDeviceIP(ctx, leaseMAC, first.Revision, "192.168.1.56")
		want := first.IP
		if externalIP {
			want = "192.168.1.57"
			if !errors.Is(err, ErrDeviceIPChanged) || saved.IP != want || reloads != 1 {
				t.Fatal(err, saved, reloads)
			}
		} else if !errors.Is(err, errUnavailable) || reloads != 2 {
			t.Fatal(err, reloads)
		}
		if data, err := os.ReadFile(dir + "/dhcp"); err != nil || !strings.Contains(string(data), "leasetime '7h'") || !strings.Contains(string(data), want) {
			t.Fatal(err, string(data))
		}
	}
}

// 两台不同设备从同一时刻的空绑定开始. 写锁内重新读取所有保留地址, 只有一次可以成功.
func TestDeviceIPUCIConcurrent(t *testing.T) {
	c, _ := isolatedDeviceIP(t, "config dnsmasq 'main'\n")
	ctx := t.Context()
	first, err := c.DeviceIP(ctx, leaseMAC)
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.DeviceIP(ctx, laptopMAC)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 2)
	for _, device := range []DeviceIPState{first, other} {
		go func() {
			_, err := c.SetDeviceIP(ctx, device.MAC, device.Revision, "192.168.1.86")
			result <- err
		}()
	}
	a, b := <-result, <-result
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, ErrDeviceIPConflict) {
		t.Fatal(a, b)
	}
}
