package openwrt

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalGateway(t *testing.T) {
	for _, tc := range []struct{ routes, want string }{
		{"default via 10.0.0.1 dev eth0\n192.168.1.0/24 dev br-lan", "192.168.240.1"},
		{"192.168.240.128/25 dev lan\nlocal 192.168.241.10 dev eth0", "192.168.242.1"},
		{"192.168.0.0/16 dev lan\n172.31.240.15/32 dev eth1", "172.31.241.1"},
		{"192.168.0.0/16 dev lan\n172.16.0.0/12 dev eth1\n10.0.0.0/8 dev wan", ""},
	} {
		if got := localGateway(tc.routes); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.routes, got, tc.want)
		}
	}
}

func TestWiFiGateway(t *testing.T) {
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		if strings.Join(cmd.Args, " ") != "/sbin/ip -4 route show table all" {
			t.Fatal("unexpected command")
		}
		_, err := io.WriteString(cmd.Stdout, "192.168.240.0/24 dev br-lan")
		return err
	}
	addresses := []wifiAddress{
		{"192.168.241.1", "255.255.255.0"},
		{"192.168.243.1", "23"},
		{"192.168.244.10/24", ""},
		{"fe80::1", ""},
	}
	gateway, err := c.wifiGateway(t.Context(), addresses)
	if err != nil || gateway != "192.168.245.1" {
		t.Fatal(gateway, err)
	}
	if _, err := c.wifiGateway(t.Context(), []wifiAddress{{"10.1.1.1", "255.0.0.0"}, {"192.168.0.1", "16"}, {"172.16.0.1/12", ""}}); err != ErrWiFiConflict {
		t.Fatal("expected exhausted address space", err)
	}
}

type testZones struct {
	name    string
	zone    *wifiZone
	events  []string
	fail    string
	changes []zoneChange
}

func testWiFiFiles(t *testing.T, c *Client) {
	t.Helper()
	c.wifiRoot = t.TempDir()
	dir := filepath.Join(c.wifiRoot, "etc/config")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"network", "dhcp", "firewall", "wireless"} {
		if err := os.WriteFile(filepath.Join(dir, pkg), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func (z *testZones) fake(t *testing.T) *Client {
	t.Helper()
	c := testClient(t)
	testWiFiFiles(t, c)
	c.run = func(cmd *exec.Cmd) error {
		var event, output string
		switch strings.Join(cmd.Args, " ") {
		case "/usr/bin/ucode -e " + localWiFiCode:
			var req zoneChange
			if json.NewDecoder(cmd.Stdin).Decode(&req) != nil || !wifiManagedName.MatchString(req.Name) {
				t.Fatal("bad request")
			}
			if z.name != "" && z.name != req.Name {
				t.Fatal("zone changed unexpectedly")
			}
			z.name = req.Name
			if req.Probe {
				z.events = append(z.events, "probe")
				return json.NewEncoder(cmd.Stdout).Encode(zoneResult{State: "ready", Existing: z.zone})
			}
			event = "apply"
			if req.Undo {
				event = "undo"
			}
			if z.fail == "shared" {
				return json.NewEncoder(cmd.Stdout).Encode(zoneResult{State: "shared"})
			}
			if z.fail == "conflict" {
				return json.NewEncoder(cmd.Stdout).Encode(zoneResult{State: "conflict"})
			}
			if (req.Before == nil) != (z.zone == nil) || z.zone != nil && *req.Before != *z.zone {
				t.Fatal("previous zone mismatch")
			}
			if req.Validate {
				return json.NewEncoder(cmd.Stdout).Encode(zoneResult{State: "applied"})
			}
			z.changes = append(z.changes, req)
			z.zone = req.After
			output = `{"state":"applied"}`
		case "/sbin/ip -4 route show table all":
			event, output = "routes", "192.168.240.0/24 dev br-lan"
		case "/sbin/fw4 check":
			event = "check"
		case "/bin/ubus call network reload":
			event = "network"
		case "/etc/init.d/firewall reload":
			event = "firewall"
		case "/etc/init.d/dnsmasq reload":
			event = "dnsmasq"
		case "/usr/sbin/nft -n list table inet capybara_wire":
			event, output = "limit", testWiFiLimitRules(z.name, z.zone)
		case "/usr/sbin/nft list chain inet fw4 forward":
			event, output = "forward", `iifname "br-`+z.name+`" jump forward_`+z.name
		case "/usr/sbin/nft list chain inet fw4 forward_" + z.name:
			event = "out"
			output = zoneJump(z.zone.LAN, "lan") + ` comment "!fw4: ` + z.name + "_lan\"\n" +
				zoneJump(z.zone.Internet, "wan") + ` comment "!fw4: ` + z.name + "_wan\"\n"
			if z.fail != "block" {
				output += "jump handle_reject comment \"!fw4: " + z.name + "_block\"\n"
			} else {
				z.fail = ""
			}
		case "/usr/sbin/nft list chain inet fw4 input_" + z.name:
			event = "admin"
			verdict := "jump handle_reject"
			if z.zone.Admin {
				verdict = "counter packets 0 bytes 0 accept"
			}
			output = verdict + ` comment "!fw4: ` + z.name + `_admin"`
		case "/usr/sbin/nft list chain inet fw4 forward_lan":
			event = "in"
			output = zoneJump(z.zone.LAN, z.name) + ` comment "!fw4: ` + z.name + `_wired"`
		default:
			t.Fatalf("unexpected command %s", cmd.Path)
		}
		z.events = append(z.events, event)
		if event == z.fail {
			z.fail = ""
			return errors.New("failed")
		}
		_, err := io.WriteString(cmd.Stdout, output)
		return err
	}
	return c
}

func TestIndependentWiFiLifecycle(t *testing.T) {
	z := testZones{}
	c := z.fake(t)
	setup, err := c.prepareWiFiNetwork(t.Context(), "", true, nil, nil, nil, nil)
	if err != nil || setup.Name != z.name || *z.zone != (wifiZone{Gateway: "192.168.241.1", Internet: true}) ||
		strings.Join(z.events, " ") != "probe routes apply check network firewall dnsmasq forward out in admin" {
		t.Fatalf("create: %v, %+v", err, z)
	}
	for _, lan := range []bool{true, false} {
		for _, internet := range []bool{true, false} {
			for _, admin := range []bool{true, false} {
				z.events = nil
				_, err := c.prepareWiFiNetwork(t.Context(), setup.Name, internet, &lan, &admin, nil, nil)
				if err != nil || *z.zone != (wifiZone{Gateway: "192.168.241.1", Internet: internet, LAN: lan, Admin: admin}) ||
					strings.Join(z.events, " ") != "probe apply check firewall forward out in admin" {
					t.Fatalf("access: %v, %+v", err, z)
				}
			}
		}
	}
	z.events = nil
	if err := c.removeWiFiNetwork(t.Context(), setup.Name, *z.zone); err != nil || z.zone != nil ||
		strings.Join(z.events, " ") != "probe apply check network firewall dnsmasq" {
		t.Fatalf("cleanup: %v, %+v", err, z)
	}
}

func TestZoneRollback(t *testing.T) {
	for _, fail := range []string{"apply", "check", "network", "firewall", "dnsmasq", "forward", "out", "in", "admin", "block"} {
		t.Run(fail, func(t *testing.T) {
			z := testZones{fail: fail}
			_, err := z.fake(t).prepareWiFiNetwork(t.Context(), "", true, nil, nil, nil, nil)
			if err == nil || z.zone != nil || len(z.changes) != 2 || !z.changes[1].Undo {
				t.Fatalf("failure: %v, %+v", err, z)
			}
		})
	}
	previous := wifiZone{LAN: true, Gateway: "192.168.244.1"}
	z := testZones{zone: &previous}
	c := z.fake(t)
	const name = "cbw1234abcd"
	setup, err := c.prepareWiFiNetwork(t.Context(), name, true, nil, nil, nil, nil)
	if err != nil || !z.zone.LAN || !z.zone.Internet {
		t.Fatal("preserve LAN", err)
	}
	if err = setup.Undo(t.Context()); err != nil || *z.zone != previous {
		t.Fatal("undo access", err)
	}
	z.fail = "network"
	if err = c.removeWiFiNetwork(t.Context(), name, previous); err == nil || *z.zone != previous {
		t.Fatal("undo delete", err)
	}
	z.fail = "shared"
	if _, err = c.prepareWiFiNetwork(t.Context(), name, false, nil, nil, nil, nil); err != ErrWiFiSharedLAN || *z.zone != previous {
		t.Fatal("shared LAN", err)
	}
	z.fail = "conflict"
	if _, err = c.prepareWiFiNetwork(t.Context(), name, false, nil, nil, nil, nil); err != ErrWiFiConflict || *z.zone != previous {
		t.Fatal("conflict", err)
	}
	if _, err = c.prepareWiFiNetwork(t.Context(), "lan", false, nil, nil, nil, nil); err != ErrWiFiConflict {
		t.Fatal("foreign zone")
	}
}

func TestWiFiManagementPorts(t *testing.T) {
	for address, want := range map[string]string{
		"0.0.0.0:8080":  "80 443 8080",
		":8099":         "80 443 8099",
		"[::]:8000":     "80 443 8000",
		"127.0.0.1:443": "80 443",
		":80":           "80 443",
		":0":            "80 443",
		":99999":        "80 443",
		":8080 22":      "80 443",
	} {
		if got := NewForListener(address).managementPorts; got != want {
			t.Errorf("address %q: got %s, want %s", address, got, want)
		}
	}
}
