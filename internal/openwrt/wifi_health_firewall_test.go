package openwrt

import (
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
)

// 使用 nft -n 的数字协议族和计数器. 同一份表包含其它热点以及防止 NAT 泄漏的拒绝规则.
const wifiHealthFW4 = `table inet fw4 {
	chain input {
		iifname "br-cbw1234abcd" jump input_cbw1234abcd comment "!fw4: Handle cbw1234abcd IPv4/IPv6 input traffic"
	}
	chain forward {
		iifname "br-cbw1234abcd" jump forward_cbw1234abcd
	}
	chain input_cbw1234abcd {
		meta nfproto 2 udp dport 67 counter packets 8 bytes 1024 accept comment "!fw4: cbw1234abcd_dhcp"
		meta nfproto 2 tcp dport 53 counter packets 0 bytes 0 accept comment "!fw4: cbw1234abcd_dns"
		meta nfproto 2 udp dport 53 counter packets 1 bytes 72 accept comment "!fw4: cbw1234abcd_dns"
		meta nfproto 2 tcp dport { 80, 443, 8080 } counter jump handle_reject comment "!fw4: cbw1234abcd_admin"
		jump reject_from_cbw1234abcd
	}
	chain forward_cbw1234abcd {
		counter packets 0 bytes 0 jump reject_to_lan comment "!fw4: cbw1234abcd_lan"
		counter packets 4 bytes 240 jump accept_to_wan comment "!fw4: cbw1234abcd_wan"
		counter jump handle_reject comment "!fw4: cbw1234abcd_block"
		jump reject_to_cbw1234abcd
	}
	chain accept_to_wan {
		meta nfproto 2 oifname "eth1" ct state 0x1 counter packets 0 bytes 0 drop comment "!fw4: Prevent NAT leakage"
		oifname { "eth1", "pppoe-wan" } counter packets 4 bytes 240 accept comment "!fw4: Accept wan IPv4/IPv6 traffic"
	}
	chain forward_cbw00000000 {
		counter jump accept_to_wan comment "!fw4: cbw00000000_wan"
	}
}
`

func TestWiFiHealthFirewall(t *testing.T) {
	const wan = `jump accept_to_wan comment "!fw4: cbw1234abcd_wan"`
	const block = `jump handle_reject comment "!fw4: cbw1234abcd_block"`
	const ports = `oifname { "eth1", "pppoe-wan" }`
	replace := func(old, next string) string {
		return strings.Replace(wifiHealthFW4, old, next, 1)
	}
	for _, tc := range []struct {
		name, table, dev, status, detail string
		offline                          bool
	}{
		{"guest", wifiHealthFW4, "eth1", "pass", "WAN", false},
		{"multiple-uplinks", wifiHealthFW4, "pppoe-wan", "pass", "WAN", false},
		{"single-uplink", replace(ports, `meta nfproto 2 oifname "eth1"`), "eth1", "pass", "WAN", false},
		{"symbolic-family", strings.ReplaceAll(wifiHealthFW4, "nfproto 2", "nfproto ipv4"), "eth1", "pass", "WAN", false},
		{"input", replace("jump input_cbw1234abcd", "jump input_lan"), "", "fail", "入站", false},
		{"early-input", replace("chain input {", "chain input {\n iifname \"br-cbw1234abcd\" counter drop"), "", "fail", "入站", false},
		{"forward", replace("jump forward_cbw1234abcd", "jump forward_lan"), "", "fail", "转发", false},
		{"dhcp", replace("udp dport 67", "udp dport 68"), "", "fail", "DHCP", false},
		{"early-dhcp", replace("chain input_cbw1234abcd {", "chain input_cbw1234abcd {\n jump handle_reject"), "", "fail", "DHCP", false},
		{"dns-tcp", replace("tcp dport 53", "tcp dport 5353"), "", "fail", "DNS", false},
		{"dns-udp", replace("nfproto 2 udp dport 53", "nfproto 10 udp dport 53"), "", "fail", "DNS", false},
		{"early-dns", replace("chain input_cbw1234abcd {", "chain input_cbw1234abcd {\n udp dport 53 drop"), "", "fail", "DNS", false},
		{"deny", replace("jump accept_to_wan", "jump reject_to_wan"), "", "fail", "公网", false},
		{"missing-block", replace(block, "return"), "", "fail", "隔离", false},
		{"early-block", strings.NewReplacer(wan, block, block, wan).Replace(wifiHealthFW4), "", "fail", "先于", false},
		{"early-drop", replace("chain forward_cbw1234abcd {", "chain forward_cbw1234abcd {\n counter drop"), "", "fail", "提前", false},
		{"early-reject-wan", replace("chain forward_cbw1234abcd {", "chain forward_cbw1234abcd {\n counter jump reject_to_wan"), "", "fail", "提前", false},
		{"local-only", replace("jump accept_to_wan", "jump reject_to_wan"), "", "pass", "关闭", true},
		{"stale-allow", wifiHealthFW4, "", "fail", "公网", true},
		{"missing-wan", replace("chain accept_to_wan", "chain accept_to_lan"), "", "fail", "WAN", false},
		{"early-wan-drop", replace("chain accept_to_wan {", "chain accept_to_wan {\n oifname \"eth1\" drop"), "eth1", "fail", "提前", false},
		{"ipv6-only", replace(ports, `meta nfproto 10 oifname "eth1"`), "eth1", "unknown", "WAN", false},
		{"via-lan", wifiHealthFW4, "br-lan", "unknown", "策略路由", false},
		{"route-unavailable", wifiHealthFW4, "error", "unknown", "路由", false},
		{"nft-unavailable", "", "", "unknown", "防火墙", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			c.run = func(cmd *exec.Cmd) error {
				switch strings.Join(cmd.Args, " ") {
				case "/usr/sbin/nft -n list table inet fw4":
					if tc.table == "" {
						return errors.New("private error")
					}
					_, err := io.WriteString(cmd.Stdout, tc.table)
					return err
				case "/sbin/ip -4 route get 1.1.1.1 from 192.168.240.1":
					if tc.dev == "" {
						t.Fatal("unexpected route lookup")
					}
					if tc.dev == "error" {
						return errors.New("private error")
					}
					_, err := io.WriteString(cmd.Stdout, "1.1.1.1 via 10.0.2.2 dev "+tc.dev+" src 10.0.2.15")
					return err
				default:
					t.Fatalf("unexpected command: %v", cmd.Args)
					return nil
				}
			}
			check := c.wifiHealthFirewall(t.Context(), "cbw1234abcd", wifiZone{Gateway: "192.168.240.1", Internet: !tc.offline})
			if check.Key != "firewall" || check.Status != tc.status || !strings.Contains(check.Detail, tc.detail) ||
				strings.Contains(check.Detail, "private error") || strings.Contains(check.Detail, "cbw1234abcd") {
				t.Fatalf("unexpected firewall result: %+v", check)
			}
		})
	}
	if got := testClient(t).wifiHealthFirewall(t.Context(), "lan", wifiZone{}); got.Status != "unknown" {
		t.Fatalf("unexpected shared LAN result: %+v", got)
	}
	if got := testClient(t).wifiHealthWAN(t.Context(), "192.168.240.1 dev eth1", []string{"accept"}); got.Status != "unknown" {
		t.Fatalf("unexpected invalid gateway result: %+v", got)
	}
}
