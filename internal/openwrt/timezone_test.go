package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"testing"
	"time"
)

const londonRule = "GMT0BST,M3.5.0/1,M10.5.0"

func TestTimezones(t *testing.T) {
	c := testClient(t)
	for _, tc := range []struct{ name, rule, want string }{
		{"Asia/Shanghai", "CST-8", "Asia/Shanghai"},
		{"", "GMT0", "UTC"},
		{"", "CST-8", "CST-8"},
	} {
		c.run = func(cmd *exec.Cmd) error {
			if cmd.Path != "/usr/bin/ucode" || !slices.Equal(cmd.Args, []string{cmd.Path, "-e", zoneReadCode}) {
				t.Fatal("unexpected query command")
			}
			return json.NewEncoder(cmd.Stdout).Encode(map[string]any{
				"name": tc.name, "rule": tc.rule, "active": true, "pending": false,
				"zones": map[string]string{"UTC": "GMT0", "Asia/Shanghai": "CST-8", "Europe/London": londonRule},
			})
		}
		got, err := c.Timezones(t.Context())
		if err != nil || got.Current != tc.want || got.Revision != Revision(zoneSetting{tc.name, tc.rule}) ||
			!slices.Equal(got.Zones, []string{"Asia/Shanghai", "Europe/London", "UTC"}) {
			t.Fatalf("timezones: %+v, %v", got, err)
		}
	}
}

func TestTimezoneValidation(t *testing.T) {
	c := testClient(t)
	for _, tc := range []struct {
		state, zone string
		want        error
	}{
		{`{}`, "UTC", errResponse},
		{`{"zones":{"UTC":"GMT0"}}`, "GMT0", ErrInvalidTimezone},
		{`{"zones":{"UTC":"GMT0"}}`, "Missing/Zone", ErrInvalidTimezone},
		{`{"zones":{"UTC":"GMT0"}}`, "UTC\n", ErrInvalidTimezone},
		{`{"zones":{"UTC":"GMT0"},"pending":true}`, "UTC", errUnavailable},
		{`{"zones":{"UTC":"GMT0"},"name":"UTC","rule":"GMT0","active":true}`, "UTC", nil},
	} {
		c.run = func(cmd *exec.Cmd) error {
			if cmd.Path != "/usr/bin/ucode" || cmd.Args[2] != zoneReadCode {
				t.Fatal("unexpected configuration write")
			}
			_, err := cmd.Stdout.Write([]byte(tc.state))
			return err
		}
		if err := c.SetTimezone(t.Context(), Revision(zoneSetting{}), tc.zone); !errors.Is(err, tc.want) {
			t.Fatalf("%q: got %v, want %v", tc.zone, err, tc.want)
		}
	}
}

func TestSetTimezone(t *testing.T) {
	old := zoneSetting{"Asia/Shanghai", "CST-8"}
	next := zoneSetting{"Europe/London", londonRule}
	for _, scenario := range []string{"apply", "reload failure", "runtime mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			c := testClient(t)
			saved, live := old, old
			writes, reloads := 0, 0
			c.run = func(cmd *exec.Cmd) error {
				if cmd.Path == "/etc/init.d/system" && slices.Equal(cmd.Args, []string{cmd.Path, "reload"}) {
					reloads++
					if reloads == 1 && scenario == "reload failure" {
						return errors.New("failed reload")
					}
					if reloads > 1 || scenario != "runtime mismatch" {
						live = saved
					}
					return nil
				}
				if cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 || cmd.Args[1] != "-e" {
					t.Fatalf("unexpected command: %v", cmd.Args)
				}
				switch cmd.Args[2] {
				case zoneReadCode:
					return json.NewEncoder(cmd.Stdout).Encode(zoneState{
						zoneSetting: saved, Active: live == saved,
						Zones: map[string]string{old.Name: old.Rule, next.Name: next.Rule},
					})
				case zoneWriteCode:
					var data [2]zoneSetting
					if err := json.NewDecoder(cmd.Stdin).Decode(&data); err != nil || data[0] != saved {
						t.Fatalf("update: %+v, %v", data, err)
					}
					saved = data[1]
					writes++
					if writes == 1 && saved != next {
						t.Fatalf("unexpected timezone or DST rule: %+v", saved)
					}
				default:
					t.Fatal("unexpected ucode program")
				}
				return nil
			}
			err := c.SetTimezone(t.Context(), Revision(old), next.Name)
			if scenario == "apply" {
				if err != nil || writes != 1 || reloads != 1 || saved != next || live != next {
					t.Fatalf("apply: %v, saved=%+v, live=%+v", err, saved, live)
				}
			} else if err != errUnavailable || writes != 2 || reloads != 2 || saved != old || live != old {
				t.Fatalf("rollback: %v, saved=%+v, live=%+v", err, saved, live)
			}
		})
	}
}

func TestSharedSystemWriteLock(t *testing.T) {
	unlock, err := lockSystem(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	c := testClient(t)
	c.run = func(*exec.Cmd) error { t.Fatal("unexpected concurrent write"); return nil }
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := c.SetTimezone(ctx, Revision(zoneSetting{}), "UTC"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("concurrent timezone update: %v", err)
	}
}
