package openwrt

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// 用真实 ucode 生成完整 nft 批次, 隔离配置与内核中的现行规则.
func accessRuleBatch(t *testing.T, args string, valid bool) string {
	t.Helper()
	path, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-")
	cmd.Stdin = strings.NewReader(accessRuleCode + "\nprint(accessRules(" + args + "));\n")
	out, err := cmd.Output()
	if !valid {
		if err == nil || ctx.Err() != nil || len(out) > 0 {
			t.Fatalf("unexpected rule batch for %s: %v %q", args, err, out)
		}
		return ""
	}
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			t.Fatalf("ucode: %v %s", err, e.Stderr)
		}
		t.Fatal(err)
	}
	body := string(out)
	if !strings.HasPrefix(body, "destroy table inet capybara_wire\ntable inet capybara_wire {\n chain cb_access_v1 { }\n") ||
		strings.Count(body, "flush ") != 1 || !strings.Contains(body, "flush chain inet fw4 capybara_access\n") ||
		!strings.HasSuffix(body, "add rule inet fw4 capybara_access "+accessDeny+"\n") {
		t.Fatalf("unexpected batch: %s", body)
	}
	return body
}

func TestAccessRulesSharedBridge(t *testing.T) {
	script := accessRuleBatch(t, `"br-lan", ["lan1","lan2","lan2"], ["br-cbw12345678","br-cbw12345678"], [80,443,8080,8080]`, true)
	for _, want := range []string{
		`hook ingress device "lan1"`, `hook ingress device "lan2"`,
		`iifname "br-lan" meta mark & 0x40000000 != 0 meta mark set meta mark & 0xbfffffff accept comment "cb-wired"`,
		`iifname "br-cbw12345678" meta nfproto ipv4 accept comment "cb-wifi-br-cbw12345678"`,
		"hook prerouting priority -450", "hook prerouting priority -90",
		"tcp dport { 80, 443, 8080 } fib daddr type != local",
		"ct original proto-dst { 80, 443, 8080 } fib daddr type != local",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("expected %q in %s", want, script)
		}
	}
	if strings.Count(script, "meta pkttype host tcp dport { 80, 443, 8080 } meta mark set meta mark | 0x40000000") != 2 ||
		strings.Count(script, "accept comment") != 2 || strings.Contains(script, `iifname "br-lan" accept`) {
		t.Fatal(script)
	}
}

func TestAccessRulesInheritLAN(t *testing.T) {
	body := accessRuleBatch(t, `"br-lan", ["lan1"], ["br-cbw12345678"], [80,443,8080], null, true`, true)
	// 首先匹配有线, 同桥无线返回 OpenWrt 原规则, 独立热点需要显式授权.
	positions := []string{
		`accept comment "cb-wired"`, `iifname "br-lan" return comment "cb-lan-inherit"`,
		`iifname "br-cbw12345678" meta nfproto ipv4 accept`, accessDeny,
	}
	if strings.Count(body, " return ") != 1 || strings.Contains(body, `iifname "br-lan" accept`) {
		t.Fatal(body)
	}
	previous := -1
	for _, marker := range positions {
		current := strings.Index(body, marker)
		if current <= previous {
			t.Fatalf("missing or misplaced %s: %s", marker, body)
		}
		previous = current
	}
	for _, args := range []string{
		`"br-lan", ["lan1"], [], [80], null, false`,
		`"br-lan", [], [], [80], null, true`,
		`"br-cbw12345678", ["lan1"], [], [80], null, true`,
		`"eth0", ["eth0"], [], [80], null, true`,
	} {
		if got := accessRuleBatch(t, args, true); strings.Contains(got, " return ") {
			t.Fatal(got)
		}
	}
}

func TestAccessRulesBridgeMAC(t *testing.T) {
	script := accessRuleBatch(t, `"br-lan", ["lan1","lan2"], [], [80,443,9090], "02:12:34:56:78:9a"`, true)
	if strings.Count(script, "ether daddr 02:12:34:56:78:9a tcp dport { 80, 443, 9090 }") != 2 || strings.Contains(script, "meta pkttype host") {
		t.Fatal(script)
	}
}

func TestAccessRulesSingleDevice(t *testing.T) {
	script := accessRuleBatch(t, `"eth0.1", ["eth0.1"], [], [80,443]`, true)
	if !strings.Contains(script, `iifname "eth0.1" accept comment "cb-wired"`) || strings.Count(script, "accept") != 1 || strings.Contains(script, "hook ") {
		t.Fatal(script)
	}
	script = accessRuleBatch(t, `"br-lan", [], ["br-cbw0abcd123"], [80,443,9090], ""`, true)
	if strings.Contains(script, "cb-wired") || strings.Count(script, "accept") != 1 || !strings.Contains(script, `"cb-wifi-br-cbw0abcd123"`) {
		t.Fatal(script)
	}
	script = accessRuleBatch(t, `"br-lan", [], [], [80,443,8080]`, true)
	if strings.Contains(script, "accept") {
		t.Fatal(script)
	}
}

func TestAccessRulesValidation(t *testing.T) {
	for _, args := range []string{
		`"lo", ["lo"], [], [80]`, `"br-lan", ["br-lan","lan1"], [], [80]`,
		`"br-lan", ["lan1\n"], [], [80]`, `"br-lan", ["lan1\""], [], [80]`,
		`"br-lan", ["longlonglonglong"], [], [80]`, `"br-lan", null, [], [80]`,
		`"br-lan", [], ["wan"], [80]`, `"br-lan", [], ["br-cbw1234567z"], [80]`,
		`"br-lan", ["br-cbw12345678"], ["br-cbw12345678"], [80]`,
		`"eth0", ["eth0"], [], []`, `"eth0", ["eth0"], [], [65536]`,
		`"eth0", ["eth0"], [], [0]`, `"eth0", ["eth0"], [], ["80"]`,
		`"br-lan", ["lan1"], [], [80], "00:00:00:00:00:00"`,
		`"br-lan", ["lan1"], [], [80], "ff:ff:ff:ff:ff:ff"`,
		`"br-lan", ["lan1"], [], [80], "02:12:34:56:78:\";"`,
	} {
		accessRuleBatch(t, args, false)
	}
}

func TestAccessRulesWiFiLimits(t *testing.T) {
	const args = `"br-lan", [], [], [80], null, false, `
	batch := accessRuleBatch(t, args+`{cbw12345678:{upload:1,download:10000000},cbw12345679:{upload:0,download:200}}`, true)
	for _, want := range []string{
		"chain wifi_upload {\n  type filter hook prerouting priority -310",
		"chain wifi_download {\n  type filter hook postrouting priority 110",
		`iifname "br-cbw12345678" limit rate over 125 bytes/second burst 65536 bytes counter drop comment "cb-limit-upload-cbw12345678-1"`,
		`oifname "br-cbw12345678" limit rate over 1250000000 bytes/second burst 65536 bytes counter drop comment "cb-limit-download-cbw12345678-10000000"`,
		`oifname "br-cbw12345679" limit rate over 25000 bytes/second`,
	} {
		if !strings.Contains(batch, want) {
			t.Errorf("missing %q in %s", want, batch)
		}
	}
	if strings.Count(batch, "limit rate over") != 3 || strings.Contains(batch, "capybara_limits") {
		t.Fatal(batch)
	}
	for _, invalid := range []string{
		`{lan:{upload:1,download:0}}`, `{cbw12345678:{upload:-1,download:1}}`,
		`{cbw12345678:{upload:1,download:10000001}}`, `{cbw12345678:{upload:"2",download:1}}`,
	} {
		accessRuleBatch(t, args+invalid, false)
	}
}
