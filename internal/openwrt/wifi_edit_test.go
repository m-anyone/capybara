package openwrt

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestWiFiEditValidation(t *testing.T) {
	c := testClient(t)
	ref := WiFiRef{ID: "home", Radio: "radio0", SSID: "家"}
	for _, pair := range [][2]string{
		{" ", ""}, {strings.Repeat("字", 11), ""}, {"客厅", "short"},
		{"客厅", "1234567中"}, {"客厅", strings.Repeat("a", 64)},
	} {
		if c.EditWiFi(t.Context(), ref, pair[0], pair[1]) != ErrInvalidWiFi {
			t.Fatal("invalid edit accepted")
		}
	}
	if c.EditWiFi(t.Context(), WiFiRef{}, "家", "") != ErrInvalidWiFi ||
		!ValidWiFiEdit("家", "") || !ValidWiFiEdit("家", strings.Repeat("~", 63)) {
		t.Fatal("unexpected edit validation")
	}
}

func TestWiFiEditUCI(t *testing.T) {
	const member = `
config wifi-iface 'home%d'
    option device 'radio%d'
    option network 'cbw1234abcd'
    option mode 'ap'
    option ssid 'Home'
    option encryption 'sae-mixed'
    option key 'old-key-01'
    option capybara_group 'dual'
    option disabled '1'
`
	const other = `
config wifi-iface 'other'
    option device 'radio1'
    option mode 'ap'
    option ssid 'Other'
    option encryption 'wpa2'
`
	ctx := t.Context()
	reloads, fail := 0, false
	c := isolatedWireless(t, testRadios+fmt.Sprintf(member, 0, 0)+fmt.Sprintf(member, 1, 1)+other, func() error {
		reloads++
		if fail {
			fail = false
			return errUnavailable
		}
		return nil
	})
	want, err := c.WiFi(ctx)
	if err != nil || len(want.Networks) != 3 || want.Networks[1].Secondary != "radio1" {
		t.Fatalf("fixture: %+v %v", want, err)
	}
	ref := testWiFiRef(want.Networks[1])
	// 在隔离 UCI 中核对两个接口保存的密钥, 测试脚本只返回匹配结果.
	check := func(key string, count int) {
		t.Helper()
		got, err := c.WiFi(ctx)
		// 双频热点改名后, 两张网卡的影响列表和配置版本也应同步变化.
		want.Radios[0].Settings.SSIDs = []string{"IoT", want.Networks[1].SSID}
		want.Radios[1].Settings.SSIDs = []string{want.Networks[1].SSID, "Other"}
		for _, radio := range want.Radios {
			radio.Settings.Revision = radio.revision("")
		}
		if len(got.Networks) == len(want.Networks) && ValidRevision(got.Networks[1].Revision) {
			want.Networks[1].Revision = got.Networks[1].Revision
		}
		if err != nil || !reflect.DeepEqual(want, got) || reloads != count {
			t.Fatalf("unexpected networks after edit: %+v, reloads=%d err=%v", got, reloads, err)
		}
		const verify = wifiCursor + `
let key = json(fs.stdin.read("all"));
printf("%J", cfg.get("wireless","home0","key") === key && cfg.get("wireless","home1","key") === key);
`
		var ok bool
		if c.runUCIScript(ctx, verify, key, &ok) != nil || !ok {
			t.Fatal("stored key mismatch")
		}
	}
	for _, name := range []string{"IoT", "Other"} {
		if err := c.EditWiFi(ctx, ref, name, "replace-me"); err != ErrWiFiConflict {
			t.Fatalf("conflict: %v", err)
		}
	}
	if err := c.EditWiFi(ctx, ref, ref.SSID, ""); err != nil {
		t.Fatal(err)
	}
	check("old-key-01", 0)
	const renamed = " 新 'WiFi' "
	if err := c.EditWiFi(ctx, ref, renamed, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.EditWiFi(ctx, ref, "过期", ""); err != ErrWiFiConflict {
		t.Fatalf("stale edit: %v", err)
	}
	ref.SSID, want.Networks[1].SSID = renamed, renamed
	check("old-key-01", 1)
	password := exampleWiFi().Password
	if err := c.EditWiFi(ctx, ref, renamed, password); err != nil {
		t.Fatal(err)
	}
	check(password, 2)
	fail = true
	if err := c.EditWiFi(ctx, ref, "New", "new-example"); err != errUnavailable {
		t.Fatalf("rollback: %v", err)
	}
	check(password, 4)
	if err := c.EditWiFi(ctx, ref, "New", "new-example"); err != nil {
		t.Fatal(err)
	}
	want.Networks[1].SSID = "New"
	check("new-example", 5)
	if err := c.EditWiFi(ctx, testWiFiRef(want.Networks[2]), "Other", "new-example"); err != ErrInvalidWiFi {
		t.Fatalf("enterprise password edit: %v", err)
	}
}

func TestWiFiEditUCIOpen(t *testing.T) {
	c := isolatedWireless(t, testRadios, func() error { return nil })
	ctx := t.Context()
	if err := c.EditWiFi(ctx, WiFiRef{ID: "iot", Radio: "radio0", SSID: "IoT"}, "Smart Home", "new-example"); err != nil {
		t.Fatal(err)
	}
	cfg, err := c.WiFi(ctx)
	if err != nil || len(cfg.Networks) != 1 || cfg.Networks[0].SSID != "Smart Home" || cfg.Networks[0].Encryption != "psk2" {
		t.Fatalf("open network: %+v %v", cfg, err)
	}
}
