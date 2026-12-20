package openwrt

import (
	"strings"
	"testing"
)

func TestAccessSSHEntry(t *testing.T) {
	if !sshEntryMatches("\t" + sshEntry + "\nct state established accept") {
		t.Fatal("missing SSH entry")
	}
	for _, input := range []string{
		"", sshEntry + "\n" + sshEntry, "ct state established accept\n" + sshEntry,
		strings.Replace(sshEntry, "br-cbw*", "*", 1), "tcp dport 22 " + sshEntry,
	} {
		if sshEntryMatches(input) {
			t.Fatalf("accepted stale SSH entry: %q", input)
		}
	}
}

const sshNetwork = `config interface 'lan'
 option device 'eth0'
config device 'cbw12345678_bridge'
 option type 'bridge'
 option name 'br-cbw12345678'
 option bridge_empty '1'
config interface 'cbw12345678'
 option proto 'static'
 option device 'br-cbw12345678'
 option ipaddr '192.168.240.1'
 option netmask '255.255.255.0'
`

const sshZone = `config zone 'cbw12345678'
 option name 'cbw12345678'
 list network 'cbw12345678'
 list device 'br-cbw12345678'
 option input 'REJECT'
 option output 'ACCEPT'
 option forward 'REJECT'
config rule 'cbw12345678_admin'
 option name 'cbw12345678_admin'
 option src 'cbw12345678'
 option family 'ipv4'
 option proto 'tcp'
 option dest_port '80 443 8080'
 option target 'ACCEPT'
`

// 直接执行随系统部署的脚本. 已有热点沿用原来的 HTTP 端口清单和管理开关.
func TestAccessNativeSSHUCI(t *testing.T) {
	write, run := nativeAccessUCI(t)
	write("network", sshNetwork)
	write("firewall", sshZone)
	write("dropbear", "config dropbear\n")
	const entry = "insert rule inet fw4 input " + sshEntry
	const bridge = `add rule inet fw4 capybara_ssh iifname "br-cbw12345678" `
	const port22 = bridge + "meta nfproto ipv4 tcp dport 22 jump capybara_access"
	const grant = `accept comment "cb-wifi-br-cbw12345678"`
	input := accessInput("80 443 8080")
	write("input", input)
	batch := run("reload", true)
	for _, rule := range []string{entry, port22, grant, accessDeny} {
		if strings.Count(batch, rule) != 1 {
			t.Fatalf("missing %q: %s", rule, batch)
		}
	}
	// 接口变更只替换端口清单. 拒绝时仍检查已有连接, 删除后交还系统.
	write("input", sshEntry+"\n"+input)
	write("firewall", strings.Replace(sshZone, "target 'ACCEPT'", "target 'REJECT'", 1))
	got := run("ifup", true)
	if strings.Contains(got, grant) || strings.Contains(got, entry) || !strings.Contains(got, port22) ||
		!strings.Contains(got, "flush chain inet fw4 capybara_ssh") {
		t.Fatal(got)
	}
	for _, config := range []string{
		"config zone 'lan'\n",
		sshZone + " option enabled '0'\n",
		sshZone + " option src_ip '192.168.240.2'\n",
		sshZone + "config zone\n option name 'wan'\n list network 'cbw12345678'\n",
	} {
		write("firewall", config)
		if got := run("ifupdate", true); strings.Contains(got, bridge) {
			t.Fatal(got)
		}
	}
	write("firewall", sshZone)
	write("input", input)
	write("ssh-chain", "chain capybara_ssh { accept }")
	run("reload", false)
	write("ssh-chain", "chain capybara_ssh {\n\t}")
	if got := run("reload", true); got != batch {
		t.Fatal(got)
	}
}

func TestAccessDropbearUCI(t *testing.T) {
	write, run := nativeAccessUCI(t)
	write("network", sshNetwork)
	write("firewall", sshZone)
	write("input", accessInput("80 443 8080"))
	write("dropbear", `config dropbear
 option Port '2222'
config dropbear
 option Port '2222'
config dropbear
 option enable 'off'
config dropbear
 option Port '65536'
config dropbear
 option Port '22 accept'
config dropbear
 option Port '2022'
 option DirectInterface 'cbw12345678'
config dropbear
 option DirectInterface 'lan'
config dropbear
 option Interface 'wan'
config dropbear
 option Interface 'lan'
 option Port '2200'
`)
	write("network.interface.lan", `{"ipv4-address":[{"address":"192.168.1.1"},{"address":"1.2.3.999"},{"address":"::1"}]}`)
	got := run("reload", true)
	if strings.Count(got, "jump capybara_access") != 3 ||
		!strings.Contains(got, "meta nfproto ipv4 tcp dport 2222 jump") ||
		!strings.Contains(got, "meta nfproto ipv4 tcp dport 2022 jump") ||
		!strings.Contains(got, "ip daddr 192.168.1.1 tcp dport 2200 jump") {
		t.Fatal(got)
	}
	write("dropbear", "config dropbear\n option enable '0'\n")
	if got := run("reload", true); strings.Contains(got, "jump capybara_access") || !strings.Contains(got, "cb-wifi-") {
		t.Fatal(got)
	}
}
