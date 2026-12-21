package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
)

func TestDeviceIPValidation(t *testing.T) {
	c := testClient(t)
	for _, ip := range []string{"0.1.2.3", "127.0.0.1", "169.254.30.8", "0.0.0.0", "224.0.0.2", "240.1.1.1", "255.255.255.255",
		"::ffff:192.168.1.3", "::1", "192.168.1.01", "192.168.1.1/24", " 192.168.1.1", "192.168.1.1\n", "192.168.1.1,ignore"} {
		if _, err := c.SetDeviceIP(t.Context(), laptopMAC, Revision(nil), ip); !errors.Is(err, ErrInvalidDeviceIP) {
			t.Fatal(ip, err)
		}
	}
	if _, err := c.DeviceIP(t.Context(), "ff:ff:ff:ff:ff:ff"); !errors.Is(err, ErrInvalidDeviceIP) {
		t.Fatal(err)
	}
	if _, err := c.SetDeviceIP(t.Context(), laptopMAC, "", ""); !errors.Is(err, ErrInvalidDeviceIP) {
		t.Fatal(err)
	}
}

func TestDeviceIPRecovery(t *testing.T) {
	// 写入回执丢失后重新启动服务. 恢复进程只重载现场值, 两次中断也只写入一次.
	c, ctx := testClient(t), t.Context()
	const address = "192.168.1.31"
	var disk deviceIPRecord
	var writes, reloads int
	var offline, pending, failReload bool
	c.run = func(cmd *exec.Cmd) error {
		if len(dhcpWrites) != 1 {
			t.Fatal("unlocked DHCP")
		}
		if cmd.Path == dnsmasqService {
			if cmd.Args[1] == "reload" {
				reloads++
				if failReload {
					return errUnavailable
				}
				if reloads == 1 {
					offline = true
				}
			}
			return nil
		}
		switch cmd.Args[2] {
		case deviceIPNetworkCode:
			_, err := io.WriteString(cmd.Stdout, testIPNetwork)
			return err
		case deviceIPCode:
			var req struct {
				MAC    string
				Before *deviceIPRecord `json:"expected"`
				After  deviceIPRecord  `json:"next"`
			}
			if err := json.NewDecoder(cmd.Stdin).Decode(&req); err != nil || req.MAC != laptopMAC {
				t.Fatal(err, req)
			}
			if offline {
				return errUnavailable
			}
			state := "ok"
			if pending {
				state = "pending"
			} else if req.Before != nil {
				change, err := c.deviceIPs().readChange(c.deviceIPPath)
				if err != nil || change == nil || *req.Before != disk {
					t.Fatal(err, change, req)
				}
				disk = req.After
				writes++
				if writes == 1 {
					offline = true
					return context.DeadlineExceeded
				}
			}
			return json.NewEncoder(cmd.Stdout).Encode(map[string]any{"state": state, "record": disk})
		default:
			t.Fatal("unexpected command")
			return errUnavailable
		}
	}
	save := func(ip string, want error) {
		t.Helper()
		_, err := c.SetDeviceIP(ctx, laptopMAC, disk.state(laptopMAC, nil).Revision, ip)
		if !errors.Is(err, want) {
			t.Fatal(ip, err, want)
		}
	}
	save(address, ErrDeviceIPRecovery)
	restarted := testClient(t)
	restarted.deviceIPPath, restarted.run = c.deviceIPPath, c.run
	offline, pending = false, true
	if err := restarted.RecoverDeviceIP(ctx); !errors.Is(err, ErrDeviceIPBlocked) {
		t.Fatal(err)
	}
	pending = false
	if err := restarted.RecoverDeviceIP(ctx); !errors.Is(err, ErrDeviceIPRecovery) {
		t.Fatal(err)
	}
	offline = false
	save(address, nil)
	if err := restarted.RecoverDeviceIP(ctx); err != nil || writes != 1 || reloads != 2 || disk.IP != address {
		t.Fatal(err, writes, reloads, disk)
	}
	// 正向和回滚重载都失败时, 现场仍是旧绑定. 恢复只补充一次加载.
	failReload = true
	save("", ErrDeviceIPRecovery)
	failReload = false
	if err := restarted.RecoverDeviceIP(ctx); err != nil || writes != 3 || reloads != 5 || disk.IP != address {
		t.Fatal(err, writes, reloads, disk)
	}
	for _, path := range []string{c.deviceIPPath, c.deviceIPPath + ".done"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal(path, err)
		}
	}
}
