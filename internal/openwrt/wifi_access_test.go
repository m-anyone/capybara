package openwrt

import (
	"context"
	"encoding/json"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const testWiFiName = "cbw1234abcd"

type testWiFiManager struct {
	t          *testing.T
	events     []string
	fail       string
	current    string
	internet   bool
	lan, admin *bool
	cancel     context.CancelFunc
}

func (m *testWiFiManager) event(step string) error {
	m.events = append(m.events, step)
	if m.fail == step {
		m.fail = ""
		return errUnavailable
	}
	return nil
}

func (m *testWiFiManager) prepareWiFiNetwork(ctx context.Context, current string, internet bool, lan, admin *bool, expected *WiFiAccessSnapshot) (wifiProvision, error) {
	if current != m.current || internet != m.internet || !reflect.DeepEqual(lan, m.lan) || !reflect.DeepEqual(admin, m.admin) {
		m.t.Fatal("wrong network or access policy")
	}
	if err := m.event("setup"); err != nil {
		return wifiProvision{}, err
	}
	// 网段变更可能使发起请求的客户端断开连接.
	m.cancel()
	return wifiProvision{Name: testWiFiName, Undo: func(ctx context.Context) error {
		if ctx.Err() != nil {
			m.t.Fatal("rollback used disconnected request context")
		}
		return m.event("undo")
	}}, nil
}

func (m *testWiFiManager) removeWiFiNetwork(ctx context.Context, name string, zone wifiZone) error {
	if name != testWiFiName || zone.Gateway != "192.168.240.1" {
		m.t.Fatal("wrong network removed")
	}
	return m.event("remove")
}

func TestWiFiAccess(t *testing.T) {
	input := exampleWiFi()
	dual := input
	dual.Internet, dual.LAN, dual.Secondary = false, true, "radio1"
	ref := WiFiRef{ID: "cfg123", Radio: input.Radio, SSID: input.SSID}
	add := wifiChange{Add: &input}
	toggle := wifiChange{Toggle: &ref, Internet: true}
	remove := wifiChange{Delete: &ref, ExpectedRadios: []string{input.Radio}}
	for _, tc := range []struct {
		name    string
		change  wifiChange
		current string
		fail    string
		events  string
		want    error
	}{
		{"add", add, "", "", "check setup write reload", nil},
		{"add dual", wifiChange{Add: &dual}, "", "", "check setup write reload", nil},
		{"migrate shared", toggle, "", "", "check setup write reload", nil},
		{"setup failure", add, "", "setup", "check setup", errUnavailable},
		{"stale migration", toggle, "", "conflict", "check setup write undo", ErrWiFiConflict},
		{"write failure", add, "", "write", "check setup write undo", errUnavailable},
		{"reload failure", add, "", "reload", "check setup write reload rollback reload undo", errUnavailable},
		{"delete independent", remove, testWiFiName, "", "check write reload remove", nil},
		{"delete shared", remove, "", "", "check write reload", nil},
		{"delete failure", remove, testWiFiName, "reload", "check write reload rollback reload", errUnavailable},
		{"cleanup failure", remove, testWiFiName, "remove", "check write reload remove rollback reload", errUnavailable},
		{"invalid cleanup target", remove, "lan", "", "check", errResponse},
		{"invalid current", toggle, "lan", "", "check", errResponse},
		{"add on occupied network", add, testWiFiName, "", "check", errResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			testWiFiFiles(t, c)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m := &testWiFiManager{t: t, fail: tc.fail, current: tc.current, cancel: cancel, internet: tc.change.Internet, lan: tc.change.LAN, admin: tc.change.Admin}
			if v := tc.change.Add; v != nil {
				m.internet, m.lan, m.admin = v.Internet, &v.LAN, &v.Admin
			}
			c.run = func(cmd *exec.Cmd) error {
				if slices.Equal(cmd.Args, []string{"/sbin/wifi", "reload"}) {
					return m.event("reload")
				}
				if slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", wifiRollbackCode}) {
					return m.event("rollback")
				}
				if !slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", wifiWriteCode}) {
					t.Fatal("unexpected command")
				}
				var change wifiChange
				if json.NewDecoder(cmd.Stdin).Decode(&change) != nil {
					t.Fatal("bad WiFi request")
				}
				reply := wifiResult{State: "ok", Before: "b2xk", After: "bmV3", Current: tc.current, LAN: tc.current != "", Admin: tc.current != ""}
				want := tc.change
				if change.Check {
					want.Check = true
					m.event("check")
					reply.State = "checked"
					if change.Delete != nil && tc.current != "" {
						reply.Zone = &wifiZone{Gateway: "192.168.240.1"}
					}
				} else {
					if err := m.event("write"); err != nil {
						return err
					}
					if want.Delete != nil {
						want.Expect, want.Current = reply.Before, tc.current
					} else {
						want.Expect, want.Current, want.Target = reply.Before, tc.current, testWiFiName
						if want.Toggle != nil && want.LAN == nil {
							want.LAN = &reply.LAN
						}
						if want.Toggle != nil && want.Admin == nil {
							want.Admin = &reply.Admin
						}
						if m.fail == "conflict" {
							reply.State = "conflict"
						}
					}
				}
				if !reflect.DeepEqual(change, want) {
					t.Fatal("incorrect WiFi target, snapshot or policy")
				}
				return json.NewEncoder(cmd.Stdout).Encode(reply)
			}
			if err := c.applyWiFi(ctx, tc.change, m); err != tc.want || strings.Join(m.events, " ") != tc.events {
				t.Fatalf("err=%v events=%v", err, m.events)
			}
		})
	}
}

// 权限单独编辑时沿用当前无线配置, 仍核对权限快照和活动频段.
func TestWiFiAccessOnly(t *testing.T) {
	off := false
	for _, tc := range []struct {
		name       string
		lan, admin *bool
		conflict   bool
	}{
		{"keep LAN and admin", nil, nil, false},
		{"disable LAN", &off, nil, false},
		{"disable admin", nil, &off, false},
		{"network changed", nil, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := wifiZone{Gateway: "192.168.240.1", LAN: true, Admin: true}
			z := testZones{name: testWiFiName, zone: &old}
			c := z.fake(t)
			run := c.run
			verified := false
			c.run = func(cmd *exec.Cmd) error {
				switch strings.Join(cmd.Args, " ") {
				case "/usr/bin/ucode -e " + wifiWriteCode:
					var change wifiChange
					if json.NewDecoder(cmd.Stdin).Decode(&change) != nil || !change.Check {
						t.Fatal("unexpected wireless write")
					}
					zone := old
					if tc.conflict {
						zone.Internet = true
					}
					return json.NewEncoder(cmd.Stdout).Encode(wifiResult{State: "checked", Before: "b2xk", Current: z.name, Zone: &zone, Initial: "same", Planned: "same"})
				case "/usr/bin/ucode -e " + wifiEditStateCode:
					return json.NewEncoder(cmd.Stdout).Encode(wifiEditState{Zone: *z.zone, Snapshot: "same", Wireless: "b2xk"})
				case "/usr/bin/ucode -e " + wifiEditRuntimeCode:
					if z.zone.Internet {
						t.Fatal("granted internet before verification")
					}
					verified = true
					return json.NewEncoder(cmd.Stdout).Encode(true)
				}
				return run(cmd)
			}
			err := c.SetWiFiAccess(t.Context(), WiFiRef{"home", "radio0", "Home"}, true, tc.lan, tc.admin, nil)
			if tc.conflict {
				if err != ErrWiFiConflict || len(z.changes) != 0 {
					t.Fatalf("overrode new permissions: %v", err)
				}
			} else if err != nil || !verified || !z.zone.Internet || z.zone.LAN != (tc.lan == nil) || z.zone.Admin != (tc.admin == nil) {
				t.Fatalf("incorrect access-only edit: %v, %v", z.zone, err)
			}
			checkPendingWiFi(t, c, "")
		})
	}
}
