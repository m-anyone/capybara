package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestWiFiRadioValidation(t *testing.T) {
	v := WiFiRadioInput{"radio0", strings.Repeat("a", 32), "auto", "HE20", ""}
	if !ValidWiFiRadioInput(v) {
		t.Fatal("valid input")
	}
	c := testClient(t)
	for _, bad := range []func(*WiFiRadioInput){
		func(in *WiFiRadioInput) { in.ID = "@wifi-device[0]" },
		func(in *WiFiRadioInput) { in.Revision = "wrong" },
		func(in *WiFiRadioInput) { in.Channel = "-1" },
		func(in *WiFiRadioInput) { in.Channel = "01" },
		func(in *WiFiRadioInput) { in.HTMode = "HE80\n" },
		func(in *WiFiRadioInput) { in.TXPower = "61" },
		func(in *WiFiRadioInput) { in.TXPower = "+1" },
	} {
		in := v
		bad(&in)
		if c.SetWiFiRadio(t.Context(), in) != ErrInvalidWiFi {
			t.Fatal("accepted invalid radio input", in)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if c.SetWiFiRadio(ctx, v) != context.Canceled {
		t.Fatal("canceled request proceeded")
	}
}

func TestWiFiRadioCapabilities(t *testing.T) {
	high := []radioFrequency{}
	for ch := 36; ch <= 64; ch += 4 {
		high = append(high, radioFrequency{Channel: ch, MHz: 5000 + 5*ch})
	}
	high = append(high,
		radioFrequency{Channel: 165, MHz: 5825},
		radioFrequency{Channel: 149, MHz: 5745, Restricted: true},
		radioFrequency{Channel: 153, MHz: 5765, Flags: []string{"no_ir"}},
		radioFrequency{Channel: 1, MHz: 2412})
	original := wifiSnapshot{
		WiFiConfig: WiFiConfig{
			Radios:   []WiFiRadio{{ID: "radio1", Band: "5g"}},
			Networks: []WiFiNetwork{{SSID: "home", Radio: "radio0", Secondary: "radio1"}, {SSID: "IoT", Radio: "radio0"}},
		},
		Details: map[string]radioDetail{"radio1": {
			Channel: "auto", HTMode: "HE80", Frequencies: high, HTModes: []string{"HE80", "HE160", "HT20", "VHT80", "fake"},
			Powers: []int{10, 0, 10, 20, -1, 61},
		}},
	}
	s := original.config().Radios[0].Settings
	if !slices.Equal(s.Channels, []int{36, 40, 44, 48, 52, 56, 60, 64, 165}) || !slices.Equal(s.DFS, []int{52, 56, 60, 64}) ||
		!slices.Equal(s.Powers, []int{0, 10, 20}) || !slices.Equal(s.SSIDs, []string{"home"}) ||
		!slices.Equal(s.HTModes, []string{"HE80", "HE160", "HT20", "VHT80"}) {
		t.Fatalf("unexpected capability list: %+v", s)
	}
	for _, tc := range []struct {
		ch, mode, power string
		ok              bool
	}{
		{"36", "HE160", "20", true}, {"auto", "HE160", "0", true}, {"44", "VHT80", "", true}, {"165", "HT20", "", true},
		{"165", "HE80", "", false}, {"149", "HT20", "", false}, {"36", "HE20", "", false}, {"36", "HE80", "21", false},
		{"1", "HE80", "", false}, {"", "HE80", "", false}, {"auto", "", "", false},
	} {
		if s.accepts(WiFiRadioInput{Channel: tc.ch, HTMode: tc.mode, TXPower: tc.power}, "5g", high) != tc.ok {
			t.Errorf("wrong validation %+v", tc)
		}
	}
	high[4].Flags = []string{"no_160mhz"}
	for _, ch := range []string{"auto", "36"} {
		if s.accepts(WiFiRadioInput{Channel: ch, HTMode: "HE160"}, "5g", high) {
			t.Fatal("ignored 160 MHz restriction")
		}
	}
	low := []radioFrequency{{Channel: 1, MHz: 2412}, {Channel: 5, MHz: 2432}}
	if !supportsWidth("2g", "HE40", 1, low) || supportsWidth("2g", "HE40", 1, low[:1]) {
		t.Fatal("2.4 GHz secondary channel")
	}
	low[0].Flags = []string{"no_ht40+"}
	if supportsWidth("2g", "HE40", 1, low) {
		t.Fatal("ignored HT40+ restriction")
	}
}

func TestWiFiRadioPreflight(t *testing.T) {
	c := testClient(t)
	testWiFiFiles(t, c)
	// 模拟网卡状态读取成功但 iwinfo 暂不可用, 可以查看原配置和关联热点.
	const snapshot = `{"radios":[{"id":"radio0","band":"2g"}],"networks":[],"details":{"radio0":{"channel":"auto","htmode":"HE20","txpower":"17"}},"before":"d2lmaQ=="}`
	c.run = func(cmd *exec.Cmd) error {
		if len(cmd.Args) != 3 || (cmd.Args[2] != wifiReadCode && cmd.Args[2] != wifiRadioCheckCode) {
			t.Fatal("unexpected write")
		}
		_, err := io.WriteString(cmd.Stdout, snapshot)
		return err
	}
	cfg, err := c.WiFi(t.Context())
	if err != nil || len(cfg.Radios) != 1 {
		t.Fatal(err)
	}
	s := cfg.Radios[0].Settings
	body, _ := json.Marshal(cfg)
	if s == nil || s.CurrentChannel != nil || s.Channels == nil || len(s.HTModes) != 0 || strings.Contains(string(body), "d2lmaQ") {
		t.Fatalf("unexpected read: %s", body)
	}
	in := WiFiRadioInput{"radio0", s.Revision, "auto", "HE20", "17"}
	if err := c.SetWiFiRadio(t.Context(), in); err != nil {
		t.Fatal("no-op", err)
	}
	in.Channel = "11"
	if err := c.SetWiFiRadio(t.Context(), in); !errors.Is(err, ErrInvalidWiFi) {
		t.Fatal("unsupported channel", err)
	}
	in.Revision = strings.Repeat("b", 32)
	if err := c.SetWiFiRadio(t.Context(), in); !errors.Is(err, ErrWiFiConflict) {
		t.Fatal("stale", err)
	}
}
