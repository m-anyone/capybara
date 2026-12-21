package openwrt

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// 模拟 netifd, hostapd 和租约信息. 正式 UCI 和暂存区均在临时目录.
const deviceIPNetworkBus = `
function net(name, subnet) {
    return {interface:name, up:true, device:"br-"+name, proto:"static",
        "ipv4-address":[{address:"192.168."+subnet+".1", mask:24}]};
}
let lanNet = net("lan", 1);
push(lanNet["ipv4-address"], {address:"192.168.1.2", mask:24});
let dump = [lanNet, net("guest", 240), net("wan", 2), net("uplink", 3), net("outside", 4),
    net("ignored", 5), net("no4", 6), net("unconfigured", 7), net("other", 8),
    {...net("down", 9),up:false}, {...net("route", 10),route:[{mask:0}]}];
let clients = {}, members = ["ap0"];
let testBus = {
    list: function() { return ["hostapd.ap0"]; },
    call: function(obj, method) {
        if (method === "getNetworkDevices") return {"br-guest":{ports:members}, ap0:{wireless:true}};
        if (method === "dump") return {interface:dump};
        if (method === "get_clients") return {clients};
        if (obj === "network.wireless") return {radio0:{interfaces:[{ifname:"ap0",config:{network:["guest"]}}]}};
        if (method === "getDHCPLeases") return {dhcp_leases:[
            {macaddr:"02:00:00:00:00:AB", ipaddr:"192.168.240.41", expires:0},
            {macaddr:"02:00:00:00:00:CD", ipaddr:"192.168.240.42", expires:90},
            {macaddr:"02:00:00:00:00:EF", ipaddr:"192.168.240.43", expires:false}
        ]};
        return {};
    }
};
let testFile = {
    read:function() { return "192.168.240.44 dev br-guest lladdr 02:00:00:00:00:cd REACHABLE"; },
    close:function() { return 0; }
};
`

func TestDeviceIPNetworkUCI(t *testing.T) {
	c, dir, _ := isolatedHostnameUCI(t)
	c.wifiRoot = dir
	const firewall = "config zone\n option name 'wan'\n list network 'uplink'\n list device 'br-outside'\n"
	dhcp := "config dnsmasq 'main'\nconfig dnsmasq 'off'\n option disabled '1'\n"
	for _, name := range []string{"lan", "guest", "wan", "uplink", "outside", "ignored", "no4", "other", "down", "route"} {
		dhcp += "config dhcp '" + name + "'\n option interface '" + name + "'\n" + map[string]string{
			"guest":   " option dhcpv4 'server'\n option dynamicdhcp '0'\n option instance 'main'\n",
			"ignored": " option ignore '1'\n",
			"no4":     " option dhcpv4 'disabled'\n",
			"other":   " option instance 'off'\n",
		}[name]
	}
	for file, contents := range map[string]string{"dhcp": dhcp, "firewall": firewall} {
		if err := os.WriteFile(dir+"/"+file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run, modify := c.run, ""
	c.run = func(cmd *exec.Cmd) error {
		if !slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", deviceIPNetworkCode}) {
			t.Fatal("unexpected command")
		}
		script := strings.NewReplacer(`require("ubus").connect(null, 1)`, "testBus",
			`fs.popen("/sbin/ip -4 neigh show", "r")`, "testFile").Replace(cmd.Args[2])
		if strings.Contains(script, "fs.popen") || strings.Contains(script, `require("ubus")`) {
			t.Fatal("unexpected live network access")
		}
		cmd.Args[2] = deviceIPNetworkBus + modify + "\n" + script
		return run(cmd)
	}
	lan := DeviceIPSubnet{CIDR: "192.168.1.0/24", Gateway: "192.168.1.1"}
	guest := DeviceIPSubnet{CIDR: "192.168.240.0/24", Gateway: "192.168.240.1"}
	check := func(ip string, want error, networks ...DeviceIPSubnet) {
		t.Helper()
		got, err := c.deviceIPNetworks(t.Context(), leaseMAC, ip)
		if !errors.Is(err, want) || !slices.Equal(got, networks) || err == nil && got == nil {
			t.Fatalf("%s: got %+v %v, want %+v %v", ip, got, err, networks, want)
		}
	}
	check("", nil, lan, guest)
	check("192.168.1.2", ErrDeviceIPSubnet, lan, guest)
	modify = `clients["02:00:00:00:00:AB"] = {assoc:true};`
	check("192.168.1.41", ErrDeviceIPSubnet, guest)
	check("192.168.240.41", nil, guest)
	for _, ip := range []string{"192.168.240.42", "192.168.240.43", "192.168.240.44"} {
		check(ip, ErrDeviceIPConflict, guest)
	}
	modify += "members = [];"
	check("", nil, guest)
	modify += "dump[1].up = false;"
	check("", nil)
	if err := os.WriteFile(dir+"/delta/dhcp", []byte("dhcp.lan.ignore='1'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("", ErrHostsPending)
}
