package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"testing"
)

type hostnameDevice struct {
	HostnameState
	actions []string
	onRead  func() error
	onWrite func(action string, next HostnameState) error
}

// 两处值独立变化, 可在写入前后模拟命令超时或外部修改.
func (d *hostnameDevice) client(t *testing.T) *Client {
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		if len(systemWrites) != 1 || cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 || cmd.Args[1] != "-e" {
			t.Fatal("expected serialized UCI command")
		}
		encode := json.NewEncoder(cmd.Stdout).Encode
		switch cmd.Args[2] {
		case hostnameReadCode:
			if d.onRead != nil {
				if err := d.onRead(); err != nil {
					return err
				}
			}
			return encode(map[string]any{"hostname": d.Hostname, "configured": d.Configured, "pending": false})
		case hostnameWriteCode:
			var pair [2]HostnameState
			if err := json.NewDecoder(cmd.Stdin).Decode(&pair); err != nil {
				t.Fatal(err)
			}
			before, next := pair[0], pair[1]
			if before != d.HostnameState {
				return encode("changed")
			}
			action := "commit"
			if before.Hostname != next.Hostname {
				if before.Configured != next.Configured || next.Hostname != next.Configured {
					t.Fatal("kernel change before persistent configuration")
				}
				action = "apply"
			} else if len(d.actions) > 0 {
				action = "rollback"
			}
			d.actions = append(d.actions, action)
			if d.onWrite != nil {
				if err := d.onWrite(action, next); err != nil {
					return err
				}
			}
			d.HostnameState = next
			return encode("ok")
		}
		t.Fatal("unexpected script")
		return nil
	}
	return c
}

func TestHostnameSave(t *testing.T) {
	before := HostnameState{"OpenWrt", "OpenWrt"}
	target := HostnameState{"Flint-2", "Flint-2"}
	saved := HostnameState{before.Hostname, target.Configured}
	external := HostnameState{"External", "External"}
	for _, tc := range []struct {
		name          string
		initial, want HostnameState
		actions       []string
		wantErr       error
	}{
		{"success", before, target, []string{"commit", "apply"}, nil},
		{"unchanged", target, target, nil, nil},
		{"retry after commit", saved, target, []string{"apply"}, nil},
		{"stale editor", external, external, nil, ErrHostnameChanged},
		{"persistent edit", HostnameState{"OpenWrt", "External"}, HostnameState{"OpenWrt", "External"}, nil, ErrHostnameChanged},
		{"failure before commit", before, before, []string{"commit"}, errUnavailable},
		{"timeout after commit", before, target, []string{"commit", "apply"}, nil},
		{"timeout after apply", before, target, []string{"commit", "apply"}, nil},
		{"external edit during commit", before, external, []string{"commit"}, ErrHostnameChanged},
		{"external edit during apply", before, external, []string{"commit", "apply"}, ErrHostnameChanged},
		{"failed apply", before, before, []string{"commit", "apply", "rollback"}, errUnavailable},
		{"rollback timeout", before, before, []string{"commit", "apply", "rollback"}, errUnavailable},
		{"rollback failure", before, saved, []string{"commit", "apply", "rollback"}, ErrHostnameUnconfirmed},
		{"external edit during rollback", before, external, []string{"commit", "apply", "rollback"}, ErrHostnameChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := hostnameDevice{HostnameState: tc.initial}
			ctx, disconnect := context.WithCancel(t.Context())
			defer disconnect()
			d.onWrite = func(action string, next HostnameState) error {
				disconnect()
				switch tc.name {
				case "failure before commit":
					return context.DeadlineExceeded
				case "timeout after " + action, action + " timeout":
					d.HostnameState = next
					return context.DeadlineExceeded
				case "external edit during " + action:
					d.HostnameState = external
					return context.DeadlineExceeded
				}
				if (action == "apply" && slices.Contains(tc.actions, "rollback")) ||
					(action == "rollback" && tc.name == "rollback failure") {
					return errUnavailable
				}
				return nil
			}
			err := d.client(t).SetHostname(ctx, before, target.Hostname)
			if !errors.Is(err, tc.wantErr) || d.HostnameState != tc.want || !slices.Equal(d.actions, tc.actions) {
				t.Fatalf("save: %v, current=%+v actions=%v", err, d.HostnameState, d.actions)
			}
		})
	}
}

func TestHostnameRetryAfterUnconfirmedSave(t *testing.T) {
	for _, step := range []string{"commit", "apply"} {
		t.Run(step, func(t *testing.T) {
			before := HostnameState{"Live", "old.name"}
			d := hostnameDevice{HostnameState: before}
			c := d.client(t)
			d.onRead = func() error {
				if len(d.actions) > 0 && d.actions[len(d.actions)-1] == step {
					return context.DeadlineExceeded
				}
				return nil
			}
			if err := c.SetHostname(t.Context(), before, "Office"); !errors.Is(err, ErrHostnameUnconfirmed) {
				t.Fatalf("missing confirmation: %v", err)
			}
			d.onRead = nil
			if err := c.SetHostname(t.Context(), before, "Office"); err != nil ||
				d.HostnameState != (HostnameState{"Office", "Office"}) || !slices.Equal(d.actions, []string{"commit", "apply"}) {
				t.Fatalf("retry: %v %+v %v", err, d.HostnameState, d.actions)
			}
		})
	}
}
