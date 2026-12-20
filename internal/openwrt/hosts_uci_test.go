package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"testing"
	"time"
)

func TestHostsUCI(t *testing.T) {
	old := []Host{{Name: "old.home", IP: "192.0.2.3"}}
	input := []Host{{Name: "Router.Home.", IP: "192.0.2.1"}, {Name: "router.home", IP: "2001:db8::2"}}
	next := []Host{{Name: "router.home", IP: "192.0.2.1"}, {Name: "router.home", IP: "2001:db8::2"}}
	for _, tc := range []struct {
		name            string
		input, want     []Host
		writes, reloads int
		wantErr         error
	}{
		{"save", input, next, 1, 1, nil},
		{"delete all", []Host{}, []Host{}, 1, 1, nil},
		{"no changes", old, old, 0, 0, nil},
		{"invalid", []Host{{Name: "bad;name", IP: "192.0.2.4"}}, old, 0, 0, ErrInvalidHosts},
		{"conflict", input, old, 1, 0, ErrHostConflict},
		{"external edit", input, old, 1, 0, ErrHostsChanged},
		{"pending at commit", input, old, 1, 0, ErrHostsPending},
		{"commit failure", input, old, 1, 0, errUnavailable},
		{"reload failure", input, old, 2, 2, errUnavailable},
		{"service failure", input, old, 2, 2, errUnavailable},
		{"readback failure", input, old, 2, 2, errUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			disk := old
			writes, reloads := 0, 0
			c.run = func(cmd *exec.Cmd) error {
				if cmd.Path == "/etc/init.d/dnsmasq" && slices.Equal(cmd.Args, []string{cmd.Path, "running"}) {
					if tc.name == "service failure" && reloads == 1 {
						return errors.New("service check failed")
					}
					return nil
				}
				if cmd.Path == "/etc/init.d/dnsmasq" && slices.Equal(cmd.Args, []string{cmd.Path, "reload"}) {
					reloads++
					if tc.name == "reload failure" && reloads == 1 {
						return errors.New("reload failed")
					}
					return nil
				}
				if cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 || cmd.Args[1] != "-e" {
					t.Fatalf("unexpected command: %v", cmd.Args)
				}
				switch cmd.Args[2] {
				case hostsCheckedReadCode:
					if tc.name == "invalid" {
						t.Fatal("queried device for an invalid request")
					}
					if tc.name == "readback failure" && reloads == 1 {
						return errors.New("readback failed")
					}
					return json.NewEncoder(cmd.Stdout).Encode(disk)
				case hostsWriteCode:
					writes++
					var data hostsUpdate
					if err := json.NewDecoder(cmd.Stdin).Decode(&data); err != nil || !slices.Equal(data.Previous, disk) || data.Next == nil {
						t.Fatalf("update: %+v, %v", data, err)
					}
					switch tc.name {
					case "conflict":
						_, err := io.WriteString(cmd.Stdout, "conflict")
						return err
					case "external edit":
						_, err := io.WriteString(cmd.Stdout, "stale")
						return err
					case "pending at commit":
						_, err := io.WriteString(cmd.Stdout, "pending")
						return err
					case "commit failure":
						return errors.New("pending changes")
					}
					disk = data.Next
					_, err := io.WriteString(cmd.Stdout, "ok")
					return err
				}
				t.Fatal("unexpected script")
				return nil
			}
			err := c.SetHosts(t.Context(), HostsRevision(old), tc.input)
			if !errors.Is(err, tc.wantErr) || !slices.Equal(disk, tc.want) || writes != tc.writes || reloads != tc.reloads {
				t.Fatalf("err=%v, disk=%+v, writes=%d, reloads=%d", err, disk, writes, reloads)
			}
		})
	}
}

func TestHostsUCIRead(t *testing.T) {
	c := testClient(t)
	for _, raw := range []string{"null", "{", `[{"name":"invalid","ip":"foo"}]`} {
		c.run = func(cmd *exec.Cmd) error {
			_, err := io.WriteString(cmd.Stdout, raw)
			return err
		}
		if _, err := c.Hosts(t.Context()); !errors.Is(err, errResponse) {
			t.Errorf("accepted malformed UCI response: %q", raw)
		}
	}
}

func TestHostsUCIWriteLock(t *testing.T) {
	dhcpWrites <- struct{}{}
	defer func() { <-dhcpWrites }()
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error { t.Fatal("unexpected concurrent write"); return nil }
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := c.SetHosts(ctx, HostsRevision(nil), []Host{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("concurrent hosts update: %v", err)
	}
}

func TestHostsStaleRevision(t *testing.T) {
	c := testClient(t)
	current := []Host{{"nas.lan", "192.168.1.10"}}
	var actions []string
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/etc/init.d/dnsmasq" {
			actions = append(actions, cmd.Args[1])
			return nil
		}
		if cmd.Path != "/usr/bin/ucode" || cmd.Args[2] != hostsCheckedReadCode {
			t.Fatalf("unexpected write: %v", cmd.Args)
		}
		return json.NewEncoder(cmd.Stdout).Encode(current)
	}
	ctx := t.Context()
	if err := c.SetHosts(ctx, "", current); !errors.Is(err, ErrInvalidHosts) {
		t.Fatalf("missing revision: %v", err)
	}
	// 旧页面提交其它目标时直接报冲突, 重试相同的目标时补做 DNS 重载.
	stale := HostsRevision([]Host{})
	for _, next := range [][]Host{{}, {{"printer.lan", "192.168.1.20"}}, {{"nas.lan", "192.168.1.30"}}} {
		if err := c.SetHosts(ctx, stale, next); !errors.Is(err, ErrHostsChanged) {
			t.Fatalf("stale save %+v: %v", next, err)
		}
	}
	if len(actions) != 0 {
		t.Fatalf("reloaded stale configuration: %v", actions)
	}
	err := c.SetHosts(ctx, stale, []Host{{"NAS.LAN.", "192.168.1.10"}})
	if err != nil || !slices.Equal(actions, []string{"reload", "running"}) {
		t.Fatalf("idempotent save: %v, actions=%v", err, actions)
	}
}
