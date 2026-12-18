package openwrt

import (
	"errors"
	"io"
	"net"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestDeviceMAC(t *testing.T) {
	if got := DeviceMAC("AA:BB:CC:DD:EE:FF"); got != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("MAC = %q", got)
	}
	for _, raw := range []string{"", "ff:ff:ff:ff:ff:ff", "00:00:00:00:00:00", "01:00:5e:01:00:01", "02-03-04-05-06-07", "ab:cd:ef:11:zz:44", "00:11:22:33:44:55:66:77"} {
		if got := DeviceMAC(raw); got != "" {
			t.Errorf("DeviceMAC(%q)=%q", raw, got)
		}
	}
}

func bridgeFixture() fstest.MapFS {
	var b []byte
	entry := func(mac string, port uint16, local byte) {
		addr, _ := net.ParseMAC(mac)
		b = append(b, addr...)
		b = append(b, byte(port), local, 0, 0, 0, 0, byte(port>>8), 0, 0, 0)
	}
	entry("02:00:00:00:00:a1", 257, 0)
	entry("02:00:00:00:00:a2", 1, 0)
	entry("02:00:00:00:00:a3", 1, 0)
	entry("02:00:00:00:00:a4", 257, 1)
	entry("02:00:00:00:00:a5", 257, 0)
	entry("02:00:00:00:00:a6", 2, 0)
	entry("02:00:00:00:00:a7", 257, 0)
	entry("33:33:00:00:00:01", 257, 0)
	return fstest.MapFS{
		"br-lan/brforward":             {Data: append(b, 0, 1, 2)},
		"br-lan/brif/lan3/port_no":     {Data: []byte("0x101\n")},
		"br-lan/brif/phy0-ap0/port_no": {Data: []byte("0x1\n")},
		"br-lan/brif/eth1/port_no":     {Data: []byte("0x2\n")},
	}
}

func TestDevicesMerge(t *testing.T) {
	signal, duration := -57, uint64(245)
	s := deviceSnapshot{
		LAN: []string{"br-lan", "eth1", "tun0", "br-guest", "lan4"},
		WAN: []string{"eth1"},
		Ports: map[string]devicePort{
			"br-lan":   {Up: true, Bridge: true, Members: []string{"lan3", "phy0-ap0", "eth1", "missing"}},
			"br-guest": {Up: true, Bridge: true},
			"phy0-ap0": {Up: true, Wired: true, Wireless: true},
			"lan3":     {Up: true, Wired: true, MAC: "02:00:00:00:00:a5"},
			"lan4":     {Up: true, Wired: true},
			"eth1":     {Up: true, Wired: true},
			"tun0":     {Up: true, Wired: true},
		},
		Stations: []deviceStation{
			{MAC: "02:00:00:00:00:A2", Dev: "phy0-ap0", SSID: "Home", Seconds: &duration, Frequency: 5180},
			{MAC: "02:00:00:00:00:a2", Dev: "phy0-ap0", Signal: &signal},
			{MAC: "02:00:00:00:00:a2", Dev: "phy1-ap0", SSID: "Home", Frequency: 2412},
			{MAC: "02:00:00:00:00:B1", Dev: "phy1-ap1", SSID: "Guest", Band: "2g"},
			{MAC: "02:00:00:00:00:A5", Dev: "phy0-ap0"},
			{MAC: "not-a-mac", Dev: "phy0-ap0"},
		},
		Hints: map[string]string{"02:00:00:00:00:A1": "wired", "02:00:00:00:00:A2": "*"},
		Leases: []deviceLease{
			{MAC: "02:00:00:00:00:A2", IP: "192.168.1.2", Name: "phone", IPs: []string{"fd00::2/128", "::1", "bad-ip"}},
			{MAC: "02:00:00:00:00:D2", IP: "192.168.1.44", Name: "lease-only"},
		},
		Neighbors: `
192.168.1.1 dev br-lan lladdr 02:00:00:00:00:A1 STALE
fe80::01 dev br-lan lladdr 02:00:00:00:00:A1 ref 1 used 0/0/0 probes 1 REACHABLE
192.168.1.2 dev br-lan lladdr 02:00:00:00:00:A2 REACHABLE
fd00::1 dev br-lan lladdr 02:00:00:00:00:A2 STALE
192.168.1.3 dev br-lan lladdr 02:00:00:00:00:A3 REACHABLE
192.168.1.4 dev br-lan lladdr 02:00:00:00:00:A4 FAILED
192.168.1.5 dev br-lan lladdr 02:00:00:00:00:A5 REACHABLE
192.168.1.6 dev eth1 lladdr 02:00:00:00:00:A6 REACHABLE
192.168.1.8 dev br-guest lladdr 02:00:00:00:00:B2 REACHABLE
192.168.1.9 dev lan4 lladdr 02:00:00:00:00:B3 REACHABLE
192.168.1.10 dev br-lan lladdr 02:00:00:00:00:D1 STALE
192.168.1.11 dev tun0 lladdr 02:00:00:00:00:D3 REACHABLE
incomplete dev br-lan lladdr`,
	}
	want := []Device{
		{MAC: "02:00:00:00:00:a1", Hostname: "wired", Addresses: []string{"192.168.1.1", "fe80::1"}, Connection: "wired", Interface: "lan3"},
		{MAC: "02:00:00:00:00:a2", Hostname: "phone", Addresses: []string{"192.168.1.2", "fd00::1", "fd00::2"}, Connection: "wifi", Interface: "phy0-ap0", SSID: "Home", Band: "5g", Signal: &signal, ConnectedSeconds: &duration},
		{MAC: "02:00:00:00:00:a7", Addresses: []string{}, Connection: "wired", Interface: "lan3"},
		{MAC: "02:00:00:00:00:b1", Addresses: []string{}, Connection: "wifi", Interface: "phy1-ap1", SSID: "Guest", Band: "2g"},
		{MAC: "02:00:00:00:00:b2", Addresses: []string{"192.168.1.8"}, Connection: "unknown", Interface: "br-guest"},
		{MAC: "02:00:00:00:00:b3", Addresses: []string{"192.168.1.9"}, Connection: "wired", Interface: "lan4"},
	}
	if got := s.devices(bridgeFixture()); !reflect.DeepEqual(got, want) {
		t.Fatalf("devices = %+v, want %+v", got, want)
	}
}

func TestDeviceAddressChanges(t *testing.T) {
	s := deviceSnapshot{
		LAN:    []string{"br-lan"},
		Ports:  map[string]devicePort{"br-lan": {Up: true, Bridge: true}},
		Leases: []deviceLease{{MAC: "02:00:00:00:00:01", IP: "192.168.1.5"}, {MAC: "02:00:00:00:00:02", IP: "192.168.1.6"}},
		Neighbors: `192.168.1.5 dev br-lan lladdr 02:00:00:00:00:02 REACHABLE
192.168.1.6 dev br-lan lladdr 02:00:00:00:00:01 STALE
fd00::9 dev br-lan lladdr 02:00:00:00:00:01 REACHABLE
fd00::9 dev br-lan lladdr 02:00:00:00:00:02 REACHABLE`,
	}
	got := s.devices(fstest.MapFS{})
	if len(got) != 2 || len(got[0].Addresses) != 0 || strings.Join(got[1].Addresses, ",") != "192.168.1.5,192.168.1.6" {
		t.Fatalf("devices = %+v", got)
	}
}

func TestDevicesRead(t *testing.T) {
	c := testClient(t)
	out := `{"ports":{"br-lan":{"up":true,"bridge":true,"members":null}},"stations":[],"leases":[],"neighbors":""}`
	c.run = func(cmd *exec.Cmd) error {
		if !reflect.DeepEqual(cmd.Args, []string{"/usr/bin/ucode", "-e", devicesCode}) {
			t.Fatal("unexpected command")
		}
		_, err := io.WriteString(cmd.Stdout, out)
		return err
	}
	got, err := c.Devices(t.Context())
	if err != nil || got == nil || len(got) > 0 {
		t.Fatalf("empty = %v,%v", got, err)
	}
	out = `{"ports":{"lo":{}},"stations":[{"mac":"02:00:00:00:00:0A","dev":"phy0-ap1","ssid":"WiFi","frequency":2462,"signal":-52,"seconds":0}]}`
	got, err = c.Devices(t.Context())
	if err != nil || len(got) != 1 || got[0].Band != "2g" || got[0].Signal == nil || *got[0].Signal != -52 || got[0].ConnectedSeconds == nil || *got[0].ConnectedSeconds != 0 {
		t.Fatalf("wifi = %v,%v", got, err)
	}
	for _, out = range []string{"{}", "bad json"} {
		if _, err := c.Devices(t.Context()); !errors.Is(err, errResponse) {
			t.Fatalf("bad response = %v", err)
		}
	}
	c.run = func(*exec.Cmd) error { return errors.New("failed") }
	if _, err := c.Devices(t.Context()); !errors.Is(err, errUnavailable) {
		t.Fatalf("command error = %v", err)
	}
}

func TestDeviceVLAN(t *testing.T) {
	s := deviceSnapshot{
		LAN: []string{"br-lan.20"},
		Ports: map[string]devicePort{
			"br-lan":    {Up: true, Bridge: true, Members: []string{"lan3"}},
			"br-lan.20": {Up: true, Wired: true},
			"lan3":      {Up: true, Wired: true, MAC: "02:00:00:00:00:a5"},
		},
		Neighbors: "10.0.20.5 dev br-lan.20 lladdr 02:00:00:00:00:a1 REACHABLE",
	}
	got := s.devices(bridgeFixture())
	if len(got) != 2 || got[0].Interface != "lan3" || got[0].Connection != "wired" {
		t.Fatalf("VLAN = %+v", got)
	}
	s.WAN = []string{"br-lan.30"}
	got = s.devices(bridgeFixture())
	if len(got) != 1 || got[0].Interface != "br-lan.20" || got[0].Connection != "unknown" {
		t.Fatalf("shared VLAN = %+v", got)
	}
}
