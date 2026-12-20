package openwrt

import (
	"os/exec"
	"strings"
	"testing"
)

// 共享 LAN 的继承状态来自真实规则, 与独立网段的可写权限分开.
func TestWiFiInheritedAccessUCI(t *testing.T) {
	const additional = `
config wifi-iface 'local'
    option device 'radio0'
    option mode 'ap'
    option network 'cb_local'
    option ssid 'Local'
config wifi-iface 'managed'
    option device 'radio0'
    option mode 'ap'
    option network 'cbw1234abcd'
    option ssid 'Managed'
`
	c := isolatedWireless(t, radioConfig+additional, func() error {
		t.Fatal("unexpected reload")
		return nil
	})
	run := c.run
	queries, fail := 0, false
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == "/usr/sbin/nft" {
			queries++
			if fail {
				return errUnavailable
			}
		}
		return run(cmd)
	}
	var revision string
	for _, available := range []bool{true, false, true} {
		fail, queries = !available, 0
		cfg, err := c.WiFi(t.Context())
		if err != nil || len(cfg.Networks) != 5 || queries != 1 {
			t.Fatalf("read: %v, networks=%d, queries=%d", err, len(cfg.Networks), queries)
		}
		for _, n := range cfg.Networks {
			if n.AdminInherited != (available && n.SSID == "Home") || n.Admin {
				t.Fatalf("unexpected policy for %s", n.ID)
			}
			if n.ID == "low" {
				if revision != "" && revision != n.Revision {
					t.Fatal("runtime rule changed the configuration revision")
				}
				revision = n.Revision
			}
		}
	}
	// 两个频段合并后依旧只覆盖原生 LAN 热点.
	c = isolatedWireless(t, strings.Replace(radioConfig, "option disabled '1'", "", 1), func() error { return nil })
	cfg, err := c.WiFi(t.Context())
	if err != nil || len(cfg.Networks) != 2 || cfg.Networks[0].Secondary == "" || !cfg.Networks[0].AdminInherited {
		t.Fatal("dual-band LAN", err)
	}
}
