package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"testing"
)

// 分开模拟正式 UCI 和 dnsmasq 已加载的记录, 只有重载成功才改变运行值.
func TestHostsCommitRecovery(t *testing.T) {
	before := []Host{{"nas.lan", "192.168.1.10"}}
	want := []Host{{"nas.lan", "192.168.1.25"}}
	other := []Host{{"nas.lan", "192.168.1.30"}}
	for _, tc := range []struct {
		name            string
		disk, live      []Host
		writes, reloads int
		err             error
	}{
		{"timeout before commit", before, before, 1, 0, errUnavailable},
		{"timeout after commit", want, want, 1, 1, nil},
		{"missing reply", want, want, 1, 1, nil},
		{"external edit after commit", other, before, 1, 0, ErrHostsChanged},
		{"pending after commit", want, before, 1, 0, ErrHostsPending},
		{"external edit during reload", other, want, 1, 1, ErrHostsChanged},
		{"external edit before rollback", other, before, 2, 1, ErrHostsChanged},
		{"lost rollback reply", before, before, 2, 2, errUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			disk, live := before, before
			writes, reloads, checks := 0, 0, 0
			ctx, disconnect := context.WithCancel(t.Context())
			defer disconnect()
			c.run = func(cmd *exec.Cmd) error {
				if len(dhcpWrites) != 1 {
					t.Fatal("released DHCP lock before completing recovery")
				}
				if cmd.Path == "/etc/init.d/dnsmasq" {
					switch cmd.Args[1] {
					case "running":
						checks++
						return nil
					case "reload":
						reloads++
						switch tc.name {
						case "external edit before rollback":
							disk = other
							return errors.New("reload failed")
						case "lost rollback reply":
							if reloads == 1 {
								return errors.New("reload failed")
							}
						}
						live = disk
						if tc.name == "external edit during reload" {
							disk = other
						}
						return nil
					}
				}
				if cmd.Path != "/usr/bin/ucode" {
					t.Fatalf("unexpected command %s", cmd.Path)
				}
				switch cmd.Args[2] {
				case hostsCheckedReadCode:
					if writes > 0 && tc.name == "pending after commit" {
						_, err := io.WriteString(cmd.Stdout, "pending")
						return err
					}
					return json.NewEncoder(cmd.Stdout).Encode(disk)
				case hostsWriteCode:
					writes++
					var data hostsUpdate
					if err := json.NewDecoder(cmd.Stdin).Decode(&data); err != nil {
						t.Fatal(err)
					}
					if !slices.Equal(data.Previous, disk) {
						_, err := io.WriteString(cmd.Stdout, "stale")
						return err
					}
					if tc.name == "timeout before commit" {
						return context.DeadlineExceeded
					}
					disk = data.Next
					disconnect()
					if tc.name == "external edit after commit" {
						disk = other
					}
					if tc.name == "missing reply" {
						return nil
					}
					return context.DeadlineExceeded
				}
				t.Fatal("unexpected UCI script")
				return nil
			}
			err := c.SetHosts(ctx, HostsRevision(before), want)
			if !errors.Is(err, tc.err) || !slices.Equal(disk, tc.disk) || !slices.Equal(live, tc.live) ||
				writes != tc.writes || reloads != tc.reloads || (err == nil && checks != 1) {
				t.Fatalf("err=%v disk=%v live=%v writes=%d reloads=%d checks=%d", err, disk, live, writes, reloads, checks)
			}
		})
	}
}

type dnsmasqStarting struct{}

func (dnsmasqStarting) Error() string { return "dnsmasq starting" }
func (dnsmasqStarting) ExitCode() int { return 1 }

func TestHostsRetryAfterLostConfirmation(t *testing.T) {
	c := testClient(t)
	disk := []Host{}
	target := []Host{{"nas.lan", "192.168.1.25"}}
	revision := HostsRevision(disk)
	writes, reloads, checks := 0, 0, 0
	readFailed := false
	pending := false
	c.run = func(cmd *exec.Cmd) error {
		switch cmd.Path {
		case "/usr/bin/ucode":
			switch cmd.Args[2] {
			case hostsCheckedReadCode:
				if pending {
					_, err := io.WriteString(cmd.Stdout, "pending")
					return err
				}
				if writes > 0 && !readFailed {
					readFailed = true
					return context.DeadlineExceeded
				}
				return json.NewEncoder(cmd.Stdout).Encode(disk)
			case hostsWriteCode:
				writes++
				disk = target
				return context.DeadlineExceeded
			}
		case "/etc/init.d/dnsmasq":
			switch cmd.Args[1] {
			case "reload":
				reloads++
				return nil
			case "running":
				checks++
				if checks == 1 {
					return errors.New("status unavailable")
				}
				if checks == 2 {
					return dnsmasqStarting{}
				}
				return nil
			}
		}
		t.Fatal("unexpected command")
		return nil
	}
	save := func() error { return c.SetHosts(t.Context(), revision, target) }
	if err := save(); !errors.Is(err, errUnavailable) || writes != 1 || reloads != 0 {
		t.Fatalf("unconfirmed commit: %v writes=%d reloads=%d", err, writes, reloads)
	}
	// 另一会话仍有待应用的 DHCP 修改, 此时重试应等待其处理完成.
	pending = true
	if err := save(); !errors.Is(err, ErrHostsPending) || writes != 1 || reloads != 0 {
		t.Fatalf("pending changes: %v writes=%d reloads=%d", err, writes, reloads)
	}
	pending = false
	// 首次重载后的状态无法确认, 再次重载时等待 procd 报告服务已启动.
	if err := save(); !errors.Is(err, errUnavailable) || writes != 1 || reloads != 1 || checks != 1 {
		t.Fatalf("unconfirmed retry: %v writes=%d checks=%d", err, writes, checks)
	}
	if err := save(); err != nil || writes != 1 || reloads != 2 || checks != 3 {
		t.Fatalf("confirmed retry: %v writes=%d reloads=%d checks=%d", err, writes, reloads, checks)
	}
}
