package openwrt

import (
	"os/exec"
	"strings"
	"testing"
)

const limitedMAC = "02:00:00:00:00:01"

func TestLimitRules(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode")
	}
	c := New()
	rows := []DeviceLimit{{MAC: limitedMAC, Upload: 1000, Download: 10_000_000}, {MAC: "02:00:00:00:00:02", Upload: 1}}
	rules, err := c.makeLimitRules(t.Context(), rows, []string{"br-lan"})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + rules.Script)
	for _, text := range []string{
		"destroy table netdev capybara_limits\ntable netdev capybara_limits {",
		`hook ingress device "br-lan" priority -300`,
		`hook egress device "br-lan" priority -300`,
		"ether type { ip, ip6 } jump up",
		"ether type { ip, ip6 } jump down",
		"ether saddr " + limitedMAC + " limit rate over 125000 bytes/second",
		"ether daddr " + limitedMAC + " limit rate over 1250000000 bytes/second",
		"ether saddr 02:00:00:00:00:02 limit rate over 125 bytes/second",
	} {
		if !strings.Contains(rules.Script, text) {
			t.Errorf("missing %q", text)
		}
	}
	if strings.Count(rules.Script, "counter drop") != 3 || !rules.active(rules.Script) ||
		!rules.active(strings.ReplaceAll(rules.Script, `"`, "")) ||
		rules.active(strings.ReplaceAll(rules.Script, "br-lan", "eth0")) {
		t.Fatal("incorrect bidirectional limits")
	}
	other, err := c.makeLimitRules(t.Context(), rows, []string{"br-lan", "br-cb-local"})
	if err != nil || !other.active(other.Script) || rules.active(other.Script) || strings.Count(other.Script, "counter drop") != 3 || strings.Count(other.Script, " jump ") != 4 {
		t.Fatal("expected shared limits on both networks")
	}
	for _, invalid := range []string{"", "br-\"lan", "br-lan\n", "br-lan;", "verylongdevicename"} {
		if _, err := c.makeLimitRules(t.Context(), rows, []string{invalid}); err != ErrLimitUnavailable {
			t.Fatalf("invalid device %q: %v", invalid, err)
		}
	}
}
