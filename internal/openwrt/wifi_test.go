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

func exampleWiFi() WiFiInput {
	return WiFiInput{Radio: "radio0", SSID: "客厅 'WiFi'", Encryption: "sae-mixed", Password: "Abc $'\\!8", Internet: true}
}

func testWiFiRef(n WiFiNetwork) WiFiRef {
	return WiFiRef{ID: n.ID, Radio: n.Radio, SSID: n.SSID, Secondary: n.Secondary}
}

func TestWiFiValidation(t *testing.T) {
	c := testClient(t)
	for _, edit := range []func(*WiFiInput){
		func(v *WiFiInput) { v.Radio = "@wifi-device[0]" },
		func(v *WiFiInput) { v.Secondary = v.Radio },
		func(v *WiFiInput) { v.Secondary = "radio1 - invalid" },
		func(v *WiFiInput) { v.SSID = "" },
		func(v *WiFiInput) { v.SSID = " \u3000 " },
		func(v *WiFiInput) { v.SSID = strings.Repeat("路", 11) },
		func(v *WiFiInput) { v.SSID = "name\n" },
		func(v *WiFiInput) { v.SSID = "name\xff" },
		func(v *WiFiInput) { v.Password = "" },
		func(v *WiFiInput) { v.Encryption, v.Password = "", "" },
		func(v *WiFiInput) { v.Password = "1234567" },
		func(v *WiFiInput) { v.Password = strings.Repeat("0", 64) },
		func(v *WiFiInput) { v.Password = "1234567\x7f" },
		func(v *WiFiInput) { v.Password = "1234567\t" },
		func(v *WiFiInput) { v.Password = "1234567中" },
		func(v *WiFiInput) { v.Encryption = "none" },
	} {
		input := exampleWiFi()
		edit(&input)
		if ValidWiFiInput(input) || c.AddWiFi(t.Context(), input) != ErrInvalidWiFi {
			t.Fatal("accepted invalid WiFi input")
		}
	}
	if !ValidWiFiInput(WiFiInput{Radio: "radio0", SSID: "Guest", Encryption: "none"}) {
		t.Fatal("rejected open WiFi")
	}
	for _, kind := range []string{"psk2", "sae-mixed", "sae"} {
		input := exampleWiFi()
		input.Encryption = kind
		input.SSID = strings.Repeat("路", 10) + "12"
		for _, n := range []int{8, 63} {
			input.Password = strings.Repeat("~", n)
			if !ValidWiFiInput(input) {
				t.Fatalf("%s, %d characters", kind, n)
			}
		}
	}
	for _, ref := range []WiFiRef{
		{ID: "bad/id", Radio: "radio0", SSID: "test"},
		{ID: "default_radio0", SSID: "test"},
		{ID: "cfg12345", Radio: "radio0", SSID: " "},
		{ID: "iot", Radio: "radio0", SSID: "home", Secondary: "radio0"},
		{ID: "iot", Radio: "radio0", SSID: "home", Secondary: "@wifi-device[1]"},
	} {
		if ValidWiFiRef(ref) || c.SetWiFiEnabled(t.Context(), ref, false) != ErrInvalidWiFi ||
			c.DeleteWiFi(t.Context(), ref) != ErrInvalidWiFi || c.SetWiFiAccess(t.Context(), ref, true, nil, nil, nil) != ErrInvalidWiFi {
			t.Fatal("accepted invalid reference")
		}
	}
}

func TestWiFiRead(t *testing.T) {
	c := testClient(t)
	data := `{"radios":[],"networks":[]}`
	c.run = func(cmd *exec.Cmd) error {
		if !slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", wifiReadCode}) || cmd.Stdin != nil {
			t.Fatal("unexpected WiFi query")
		}
		_, err := io.WriteString(cmd.Stdout, data)
		return err
	}
	cfg, err := c.WiFi(t.Context())
	if err != nil || cfg.Radios == nil || cfg.Networks == nil {
		t.Fatalf("missing wireless: %+v %v", cfg, err)
	}
	data = `{"radios":[{"id":"radio0","band":"5g","disabled":true}],"networks":[{"id":"default_radio0","radio":"radio0","ssid":"home","encryption":"psk2","disabled":true,"canToggle":true,"internet":false,"key":"private-value"}]}`
	cfg, err = c.WiFi(t.Context())
	out, _ := json.Marshal(cfg)
	if err != nil || len(cfg.Radios) != 1 || cfg.Radios[0].Band != "5g" || len(cfg.Networks) != 1 || cfg.Networks[0].Internet || !cfg.Networks[0].CanToggle || strings.Contains(string(out), "private-value") {
		t.Fatalf("networks: %+v %v", cfg, err)
	}
	data = `{"radios":[{"id":"radio0","band":"2g"},{"id":"radio1","band":"5g"}],"networks":[{"id":"cfg01","radio":"radio0","secondary":"radio1","ssid":"home","encryption":"psk2","canChangeBands":true,"connected":3,"lan":true,"admin":true,"gateway":"192.168.240.1"}]}`
	cfg, err = c.WiFi(t.Context())
	if err != nil || len(cfg.Networks) != 1 || cfg.Networks[0].Secondary != "radio1" || !cfg.Networks[0].CanChangeBands ||
		!cfg.Networks[0].LAN || !cfg.Networks[0].Admin || cfg.Networks[0].Gateway != "192.168.240.1" || cfg.Networks[0].Connected == nil || *cfg.Networks[0].Connected != 3 {
		t.Fatalf("dual-band: %+v %v", cfg, err)
	}
	for _, data = range []string{"null", "malformed", `{"radios":[]}`} {
		if _, err := c.WiFi(t.Context()); err != errResponse {
			t.Fatalf("bad response: %v", err)
		}
	}
}

func TestWiFiChanges(t *testing.T) {
	input := exampleWiFi()
	ref := WiFiRef{ID: "default_radio0", Radio: input.Radio, SSID: input.SSID}
	edit := wifiChange{Edit: &wifiEdit{WiFiRef: ref, NewSSID: "新 WiFi", Password: input.Password}}
	enable := wifiChange{Power: &wifiPower{WiFiRef: ref, Enabled: true}}
	disable := wifiChange{Power: &wifiPower{WiFiRef: ref, Enabled: false}}
	bands := wifiChange{Bands: &ref, Radios: []string{"radio0", "radio1"}}
	remove := wifiChange{Delete: &WiFiRef{ID: ref.ID, Radio: ref.Radio, SSID: ref.SSID, Secondary: "radio1"}}
	for _, tc := range []struct {
		name    string
		change  wifiChange
		state   string
		want    error
		reloads int
	}{
		{"edit", edit, "ok", nil, 1},
		{"edit without change", edit, "same", nil, 0},
		{"edit name in use", edit, "conflict", ErrWiFiConflict, 0},
		{"edit reload failure", edit, "ok", errUnavailable, 2},
		{"enable", enable, "ok", nil, 1},
		{"disable", disable, "ok", nil, 1},
		{"already enabled", enable, "same", nil, 0},
		{"already disabled", disable, "same", nil, 0},
		{"other interfaces on blocked radio", enable, "conflict", ErrWiFiConflict, 0},
		{"power reload failure", disable, "ok", errUnavailable, 2},
		{"single to dual", bands, "ok", nil, 1},
		{"switch to single", wifiChange{Bands: &ref, Radios: []string{"radio1"}}, "ok", nil, 1},
		{"same bands", bands, "same", nil, 0},
		{"conflicting bands", bands, "conflict", ErrWiFiConflict, 0},
		{"unsupported band combination", bands, "invalid", ErrInvalidWiFi, 0},
		{"delete", remove, "ok", nil, 1},
		{"incompatible encryption", wifiChange{Add: &input}, "invalid", ErrInvalidWiFi, 0},
		{"disabled radio in use", wifiChange{Add: &input}, "conflict", ErrWiFiConflict, 0},
		{"stale reference", remove, "conflict", ErrWiFiConflict, 0},
		{"custom network", wifiChange{Toggle: &ref, Internet: true}, "conflict", ErrWiFiConflict, 0},
		{"unexpected reply", wifiChange{Add: &input}, "", errResponse, 0},
		{"commit failure", wifiChange{Add: &input}, "fail", errUnavailable, 0},
		{"reload failure", bands, "ok", errUnavailable, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			testWiFiFiles(t, c)
			response := wifiResult{State: tc.state, Before: "b2xk", After: "bmV3"}
			writes, reloads, undo := 0, 0, 0
			c.run = func(cmd *exec.Cmd) error {
				if slices.Equal(cmd.Args, []string{"/sbin/wifi", "reload"}) {
					reloads++
					if strings.HasSuffix(tc.name, "reload failure") && reloads == 1 {
						return errors.New("reload failed")
					}
					return nil
				}
				if cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 || cmd.Args[1] != "-e" || cmd.Stdin == nil {
					t.Fatal("unexpected WiFi command")
				}
				switch cmd.Args[2] {
				case wifiWriteCode:
					if tc.change.Delete != nil && tc.state == "ok" && writes == 0 {
						var check wifiChange
						if json.NewDecoder(cmd.Stdin).Decode(&check) != nil || !check.Check || check.Delete == nil ||
							*check.Delete != *tc.change.Delete {
							t.Fatal("missing deletion preflight")
						}
						writes++
						return json.NewEncoder(cmd.Stdout).Encode(wifiResult{State: "checked", Before: response.Before})
					}
					writes++
					change := tc.change
					change.Check = change.Add != nil || change.Toggle != nil
					if change.Delete != nil {
						change.Check = writes == 1
						if !change.Check {
							change.Expect = response.Before
						}
					}
					want, _ := json.Marshal(change)
					got, err := io.ReadAll(cmd.Stdin)
					if err != nil || string(got) != string(want) {
						t.Fatal("incorrect WiFi request body")
					}
					if tc.state == "fail" {
						return errors.New("private configuration error")
					}
					return json.NewEncoder(cmd.Stdout).Encode(response)
				case wifiRollbackCode:
					undo++
					var restored wifiResult
					if json.NewDecoder(cmd.Stdin).Decode(&restored) != nil || restored != response {
						t.Fatal("incorrect rollback data")
					}
					return nil
				}
				t.Fatal("unexpected WiFi script")
				return nil
			}
			var err error
			switch {
			case tc.change.Edit != nil:
				err = c.EditWiFi(t.Context(), ref, tc.change.Edit.NewSSID, tc.change.Edit.Password)
			case tc.change.Add != nil:
				err = c.AddWiFi(t.Context(), *tc.change.Add)
			case tc.change.Power != nil:
				err = c.SetWiFiEnabled(t.Context(), ref, tc.change.Power.Enabled)
			case tc.change.Bands != nil:
				err = c.SetWiFiBands(t.Context(), ref, tc.change.Radios)
			case tc.change.Delete != nil:
				err = c.DeleteWiFi(t.Context(), *tc.change.Delete)
			default:
				err = c.SetWiFiAccess(t.Context(), ref, true, nil, nil, nil)
			}
			wantWrites := 1
			if tc.change.Delete != nil && tc.state == "ok" {
				wantWrites++
			}
			if err != tc.want || writes != wantWrites || reloads != tc.reloads || undo != tc.reloads/2 {
				t.Fatalf("err=%v writes=%d reloads=%d undo=%d", err, writes, reloads, undo)
			}
		})
	}
}

func TestWiFiWriteLock(t *testing.T) {
	c := testClient(t)
	wifiWrites <- struct{}{}
	defer func() { <-wifiWrites }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.AddWiFi(ctx, exampleWiFi()); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestWiFiBandSelection(t *testing.T) {
	c := testClient(t)
	ref := WiFiRef{ID: "default_radio0", Radio: "radio0", SSID: "Home"}
	for _, radios := range [][]string{nil, {}, {""}, {"radio1", ""}, {"radio0", "radio0"}, {"radio0", "@default"}, {"radio0", "radio1", "radio2"}} {
		if ValidWiFiBands(radios) || c.SetWiFiBands(t.Context(), ref, radios) != ErrInvalidWiFi {
			t.Fatalf("invalid radios %v", radios)
		}
	}
	if c.SetWiFiBands(t.Context(), WiFiRef{}, []string{"radio0"}) != ErrInvalidWiFi {
		t.Fatal("invalid WiFi ref")
	}
}
