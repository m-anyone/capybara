package openwrt

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestDeviceIPNetworkSelection(t *testing.T) {
	const mac = "02:00:00:00:00:a1"
	const old = "192.168.1.55 dev br-lan lladdr " + mac
	lan := deviceIPNetwork{Device: "br-lan", Gateway: "192.168.1.1", Mask: 24}
	wifi := deviceIPNetwork{Device: "br-guest", Gateway: "192.168.240.1", Mask: 24}
	networks := []deviceIPNetwork{wifi, lan, lan}
	lease := []deviceLease{{MAC: strings.ToUpper(mac), IP: "192.168.240.101"}}
	for _, tc := range []struct {
		name      string
		attached  []string
		wired     bool
		neighbors string
		leases    []deviceLease
		want      []string
	}{
		{"unknown", nil, false, "", nil, []string{lan.Gateway, wifi.Gateway}},
		{"new AP", []string{wifi.Device}, false, "", nil, []string{wifi.Gateway}},
		{"roaming", []string{wifi.Device}, true, old + " REACHABLE",
			[]deviceLease{{MAC: mac, IP: "192.168.1.55"}}, []string{wifi.Gateway}},
		{"wireless outside DHCP", []string{"br-other"}, false, old + " STALE", lease, nil},
		{"wired", nil, true, "", lease, []string{lan.Gateway}},
		{"active neighbor", nil, false, old + " REACHABLE", lease, []string{lan.Gateway}},
		{"active lease", nil, false, old + " STALE", lease, []string{wifi.Gateway}},
		{"old neighbor", nil, false, old + " STALE", nil, []string{lan.Gateway}},
		{"failed neighbor", nil, false, old + " FAILED", nil, []string{lan.Gateway, wifi.Gateway}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := deviceIPSnapshot{Networks: slices.Clone(networks), Attached: tc.attached, Leases: tc.leases, Neighbors: tc.neighbors}
			if tc.wired {
				s.Networks[1].Members = []string{"lan3"}
			}
			subnets, err := s.subnets(bridgeFixture(), mac, "")
			var got []string
			for _, subnet := range subnets {
				got = append(got, subnet.Gateway)
			}
			if err != nil || subnets == nil || !slices.Equal(got, tc.want) {
				t.Fatalf("want %v, got %+v %v", tc.want, subnets, err)
			}
		})
	}
}

func TestDeviceIPNetworkAddresses(t *testing.T) {
	const mac, other = "02:00:00:00:00:aa", "02:00:00:00:00:bb"
	s := deviceIPSnapshot{
		Networks: []deviceIPNetwork{
			{Device: "br-lan", Gateway: "192.168.11.1", Mask: 23},
			{Device: "br-lan", Gateway: "192.168.12.1", Mask: 31},
			{Device: "br-guest", Gateway: "192.168.240.1", Mask: 24},
		},
		Attached: []string{"br-lan"}, Gateways: []string{"192.168.11.2"},
		Leases: []deviceLease{{MAC: mac, IP: "192.168.10.100"}, {MAC: other, IP: "192.168.11.101"}},
	}
	check := func(ip string, want error) {
		t.Helper()
		got, err := s.subnets(bridgeFixture(), mac, ip)
		if !errors.Is(err, want) || !slices.Equal(got, []DeviceIPSubnet{{CIDR: "192.168.10.0/23", Gateway: "192.168.11.1"}}) {
			t.Fatalf("%s: got %+v %v, want %v", ip, got, err, want)
		}
	}
	for _, ip := range []string{"192.168.10.0", "192.168.11.255", "192.168.11.1", "192.168.11.2", "192.168.240.2"} {
		check(ip, ErrDeviceIPSubnet)
	}
	for _, ip := range []string{"192.168.10.100", "192.168.10.3", "192.168.10.255", "192.168.11.0"} {
		check(ip, nil)
	}
	check("192.168.11.101", ErrDeviceIPConflict)
	for _, state := range []string{"REACHABLE", "STALE", "DELAY", "PROBE", "PERMANENT"} {
		s.Neighbors = "192.168.10.100 dev br-lan lladdr " + other + " " + state
		check("192.168.10.100", ErrDeviceIPConflict)
		s.Neighbors = "192.168.10.100 dev br-lan lladdr " + mac + " " + state
		check("192.168.10.100", nil)
	}
	s.Neighbors = "192.168.10.100 dev br-lan lladdr " + other + " FAILED\n192.168.10.100 dev br-lan INCOMPLETE"
	check("192.168.10.100", nil)
}
