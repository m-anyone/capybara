package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const laptopMAC = "02:34:56:78:90:ab"

func TestDeviceHostnameValidation(t *testing.T) {
	c := testClient(t)
	for _, name := range []string{"", "M", "host-1", "3ds", strings.Repeat("y", 63)} {
		if !ValidDeviceHostname(name) {
			t.Fatal(name)
		}
	}
	for _, name := range []string{" Mac", "Mac.lan", "a\n", "-a", "a-", "中文", "host,ignore", "ignore",
		"INFINITE", "0", "5m", "24H", "10w", strings.Repeat("x", 64)} {
		if _, err := c.SetDeviceHostname(t.Context(), laptopMAC, Revision(nil), name); !errors.Is(err, ErrInvalidHostname) {
			t.Fatal(name, err)
		}
	}
	if _, err := c.DeviceHostname(t.Context(), "01:00:00:00:00:00"); !errors.Is(err, ErrInvalidHostname) {
		t.Fatal(err)
	}
	if _, err := c.SetDeviceHostname(t.Context(), laptopMAC, "", "mac"); !errors.Is(err, ErrInvalidHostname) {
		t.Fatal(err)
	}
}

// 将正式配置和 DNS 服务已加载的名称分开, 每次写入前都检查锁和恢复记录.
type nameFixture struct {
	c                          *Client
	disk, live                 deviceNameRecord
	writes, reloads            int
	readFail, stopped, pending bool
	onWrite                    func() error
	onReload                   func() error
}

func testDeviceName(t *testing.T) *nameFixture {
	t.Helper()
	initial := deviceNameRecord{"absent", ""}
	f := &nameFixture{c: testClient(t), disk: initial, live: initial}
	f.c.run = func(cmd *exec.Cmd) error {
		if len(dhcpWrites) != 1 {
			t.Fatal("DHCP lock")
		}
		if cmd.Path == dnsmasqService {
			switch cmd.Args[1] {
			case "running":
				if f.stopped {
					return errUnavailable
				}
				return nil
			case "reload":
				f.reloads++
				if f.onReload != nil {
					if err := f.onReload(); err != nil {
						return err
					}
				}
				f.live = f.disk
				return nil
			}
		}
		if cmd.Path != "/usr/bin/ucode" || cmd.Args[2] != deviceHostnameCode {
			t.Fatal("unexpected command", cmd.Path)
		}
		var req deviceChange[deviceNameRecord]
		if err := json.NewDecoder(cmd.Stdin).Decode(&req); err != nil || req.MAC != laptopMAC {
			t.Fatal(req, err)
		}
		result := "ok"
		switch {
		case f.pending:
			result = "pending"
		case req.Before.Kind != "":
			if change, err := f.c.deviceNames().readChange(f.c.deviceNamePath); err != nil || change == nil {
				t.Fatal("missing journal", err)
			}
			f.writes++
			if req.Before != f.disk {
				result = "changed"
			} else {
				f.disk = req.After
				if f.onWrite != nil {
					if err := f.onWrite(); err != nil {
						return err
					}
				}
			}
		case f.readFail:
			return errUnavailable
		}
		return json.NewEncoder(cmd.Stdout).Encode(map[string]any{"state": result, "record": f.disk})
	}
	return f
}

func (f *nameFixture) save(ctx context.Context, name string) (DeviceHostnameState, error) {
	return f.c.SetDeviceHostname(ctx, laptopMAC, f.disk.state(laptopMAC).Revision, name)
}

func (f *nameFixture) clean(t *testing.T) {
	t.Helper()
	for _, path := range []string{f.c.deviceNamePath, f.c.deviceNamePath + ".done"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("journal left", path)
		}
	}
}

func TestDeviceHostnameCommit(t *testing.T) {
	f := testDeviceName(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first, err := f.c.DeviceHostname(ctx, strings.ToUpper(laptopMAC))
	if err != nil || first != f.disk.state(laptopMAC) {
		t.Fatal(first, err)
	}
	// 浏览器断开, UCI 也丢失了提交回执. 回读确认后仅执行一次重载.
	f.onWrite = func() error { cancel(); return context.DeadlineExceeded }
	saved, err := f.save(ctx, "Jupiter")
	if err != nil || saved.Hostname != "Jupiter" || saved != f.live.state(laptopMAC) || saved != f.disk.state(laptopMAC) {
		t.Fatal(saved, err)
	}
	current, err := f.c.SetDeviceHostname(t.Context(), laptopMAC, first.Revision, "Mars")
	if !errors.Is(err, ErrHostnameChanged) || current != saved {
		t.Fatal(current, err)
	}
	if _, err := f.save(t.Context(), "Jupiter"); err != nil || f.writes != 1 || f.reloads != 1 {
		t.Fatal(err, f.writes, f.reloads)
	}
	if _, err := f.c.SetDeviceHostname(t.Context(), laptopMAC, current.Revision, "Mars"); err != nil || f.live.Hostname != "Mars" {
		t.Fatal(f.live, err)
	}
	if _, err := f.save(t.Context(), ""); err != nil || f.live.Kind != "absent" {
		t.Fatal(f.live, err)
	}
	f.clean(t)
}

func TestDeviceHostnameRollback(t *testing.T) {
	for _, external := range []bool{false, true} {
		f := testDeviceName(t)
		before := deviceNameRecord{"existing", "Old.lan"}
		f.disk, f.live = before, before
		f.onReload = func() error {
			if f.reloads == 1 {
				if external {
					f.disk.Hostname = "Admin"
				}
				return errUnavailable
			}
			return nil
		}
		current, err := f.save(t.Context(), "After")
		if external {
			if !errors.Is(err, ErrHostnameChanged) || current.Hostname != "Admin" || f.disk.Hostname != "Admin" || f.reloads != 1 {
				t.Fatal(current, err, f.disk)
			}
		} else if !errors.Is(err, errUnavailable) || f.live != before || f.disk != before || f.reloads != 2 {
			t.Fatal(f.disk, f.live, err)
		}
		f.clean(t)
	}
}

func TestDeviceHostnameLock(t *testing.T) {
	f := testDeviceName(t)
	dhcpWrites <- struct{}{}
	defer func() { <-dhcpWrites }()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	if _, err := f.save(ctx, "Office"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := f.c.RecoverDeviceHostname(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	f.clean(t)
}
