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

const healthGuest = `{
	"ap":{"id":"low","radio":"radio0","secondary":"radio1","ssid":"青青草原","gateway":"192.168.240.1","internet":true},
	"name":"cbw1234abcd",
	"runtime":{"radio0":{"up":true,"status":"ENABLED"},"radio1":{"up":true,"status":"ENABLED"}},
	"link":{"up":true,"device":"br-cbw1234abcd","attached":true,"addresses":[{"address":"192.168.240.1","mask":24}]}
}`

func checkHealthStates(t *testing.T, report WiFiHealth, want string) {
	t.Helper()
	var states []string
	for _, item := range report.Checks {
		if item.Detail == "" || (item.Key == "radio") != (item.Radio != "") {
			t.Fatalf("incomplete result: %+v", item)
		}
		states = append(states, item.Status)
	}
	if !slices.Equal(states, strings.Fields(want)) {
		t.Fatalf("want %s, got %v: %+v", want, states, report)
	}
}

func TestWiFiHealthReport(t *testing.T) {
	const ready = "pass pass pass pass pass pass pass"
	change := func(from, to string) string { return strings.Replace(healthGuest, from, to, 1) }
	for _, tc := range []struct {
		name, snapshot, want string
		skip                 bool
	}{
		{"public only", healthGuest, ready, false},
		{"has lease", change(`"ap":{`, `"leases":1,"ap":{"connected":1,`), ready, false},
		{"no lease", change(`"ap":{`, `"leases":0,"ap":{"connected":1,`), "pass pass pass unknown pass pass pass", false},
		{"other band failed", change(`"radio1":{"up":true`, `"radio1":{"up":false`), "pass fail pass pass pass pass pass", false},
		{"DFS", change("ENABLED", "DFS"), "unknown pass pass pass pass pass pass", false},
		{"missing pool", healthGuest, "pass pass pass fail pass pass pass", false},
		{"missing rules", healthGuest, "pass pass pass pass pass unknown pass", false},
		{"no DNS", healthGuest, "pass pass pass pass fail pass pass", false},
		{"no upstream", healthGuest, "pass pass pass pass pass pass fail", false},
		{"local only", change(`"internet":true`, `"internet":false`), "pass pass pass pass skip pass skip", true},
		{"disabled", change(`"internet":true`, `"disabled":true`), "skip skip skip skip skip skip skip", true},
		{"wrong IP", change(`"address":"192.168.240.1"`, `"address":"192.168.241.1"`), "pass pass fail pass skip pass skip", true},
		{"wrong mask", change(`"mask":24`, `"mask":16`), "pass pass fail pass skip pass skip", true},
		{"wrong bridge", change("br-cbw1234abcd", "br-lan"), "pass pass fail pass skip pass skip", true},
		{"detached", change(`"attached":true`, `"attached":false`), "pass pass fail pass skip pass skip", true},
		{"pending", change(`"link":{"up":true`, `"link":{"pending":true,"up":false`), "pass pass unknown pass skip pass skip", true},
		{"shared", change(`"name":"cbw1234abcd"`, `"name":"lan"`), "pass pass pass unknown pass unknown pass", false},
		{"custom", change(`"name":"cbw1234abcd"`, `"name":"custom"`), "pass pass pass unknown skip unknown skip", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := healthDHCPPool
			if tc.name == "missing pool" {
				pool = "dhcp-range=set:lan,192.168.1.100,192.168.1.249,255.255.255.0,12h\n"
			}
			c := healthDHCPClient(t, map[string]string{"main": pool})
			c.run = func(cmd *exec.Cmd) error {
				var out string
				switch strings.Join(cmd.Args, " ") {
				case "/usr/bin/ucode -e " + wifiHealthCode:
					out = tc.snapshot
				case "/usr/bin/ucode -e " + wifiHealthConfirmCode:
					out = "true"
				case "/usr/bin/ucode -e " + wifiHealthDHCPCode:
					out = `{"state":"check","ids":["main"],"start":100,"count":150}`
				case "/usr/sbin/nft -n list table inet fw4":
					if tc.name == "missing rules" {
						return errUnavailable
					}
					out = wifiHealthFW4
					if tc.name == "local only" {
						out = strings.Replace(out, "jump accept_to_wan", "jump reject_to_wan", 1)
					}
				case "/sbin/ip -4 route get 1.1.1.1 from 192.168.240.1":
					out = "1.1.1.1 via 10.0.2.2 dev eth1"
				default:
					t.Errorf("unexpected command %s", cmd.Path)
					return errUnavailable
				}
				_, err := io.WriteString(cmd.Stdout, out)
				return err
			}
			probe := func(key, fail string) wifiHealthProbe {
				return func(_ context.Context, gateway string) WiFiHealthCheck {
					if tc.skip || gateway != healthDHCPIP {
						t.Errorf("unexpected network probe %s %s", key, gateway)
					}
					if tc.name == fail {
						return healthCheck(key, "fail", "failed")
					}
					return healthCheck(key, "pass", "ok")
				}
			}
			report, err := c.checkWiFiHealth(t.Context(), WiFiHealthTarget{"low", strings.Repeat("a", 32)}, probe("dns", "no DNS"), probe("internet", "no upstream"))
			if err != nil {
				t.Fatal(err)
			}
			checkHealthStates(t, report, tc.want)
			if report.Checks[0].Radio != "radio0" || report.Checks[1].Radio != "radio1" {
				t.Fatal("wrong band")
			}
			raw, _ := json.Marshal(report)
			if strings.Contains(string(raw), "cbw1234abcd") || strings.Contains(string(raw), "青青草原") {
				t.Fatal("internal identifiers in health result")
			}
		})
	}
}

func TestWiFiHealthTarget(t *testing.T) {
	c := testClient(t)
	target := WiFiHealthTarget{"low", strings.Repeat("a", 32)}
	for _, invalid := range []WiFiHealthTarget{{"../../wifi", target.Revision}, {"low", "bad"}, {"", target.Revision}} {
		if _, err := c.WiFiHealth(t.Context(), invalid); err != ErrInvalidWiFi {
			t.Fatal(err)
		}
	}
	// 查询前或探测途中修改配置均应提示重新打开.
	for _, conflict := range []bool{true, false} {
		c.run = func(cmd *exec.Cmd) error {
			switch cmd.Args[2] {
			case wifiHealthCode:
				if conflict {
					return json.NewEncoder(cmd.Stdout).Encode(map[string]bool{"conflict": true})
				}
				_, err := io.WriteString(cmd.Stdout, `{"ap":{"id":"low","radio":"radio0"},"name":"cb_local"}`)
				return err
			case wifiHealthConfirmCode:
				return json.NewEncoder(cmd.Stdout).Encode(false)
			default:
				return errors.New("unexpected query")
			}
		}
		if report, err := c.WiFiHealth(t.Context(), target); err != ErrWiFiConflict || len(report.Checks) != 0 {
			t.Fatal(report, err)
		}
	}
}
