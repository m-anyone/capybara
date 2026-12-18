package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

type mockLimitSystem struct {
	rows                            []DeviceLimit
	table, flow, fail               string
	net                             limitNetwork
	writes, checks, apply, commands int
}

func (s *mockLimitSystem) client(t *testing.T) *Client {
	t.Helper()
	c := testClient(t)
	c.stat = func(path string) (os.FileInfo, error) {
		if path != LimitConfigPath {
			t.Fatal("unexpected stat")
		}
		if s.rows == nil {
			return nil, os.ErrNotExist
		}
		return (fstest.MapFS{"config": {}}).Stat("config")
	}
	fail := errors.New("private system output")
	c.run = func(cmd *exec.Cmd) error {
		s.commands++
		if cmd.Path == "/usr/bin/ucode" && len(cmd.Args) == 3 && cmd.Args[1] == "-e" {
			enc := json.NewEncoder(cmd.Stdout)
			switch cmd.Args[2] {
			case limitNetworkCode:
				return enc.Encode(s.net)
			case limitsReadCode:
				return enc.Encode(s.rows)
			case limitsWriteCode:
				var update struct{ Previous, Next []DeviceLimit }
				if err := json.NewDecoder(cmd.Stdin).Decode(&update); err != nil || !slices.Equal(update.Previous, s.rows) || update.Next == nil {
					t.Fatal("unexpected UCI transaction")
				}
				if s.fail == "uci" {
					return fail
				}
				s.writes++
				s.rows = update.Next
				return enc.Encode(map[string]string{"state": "ok"})
			}
		}
		if cmd.Path != "/usr/sbin/nft" {
			t.Fatalf("unexpected executable: %s", cmd.Path)
		}
		switch strings.Join(cmd.Args[1:], " ") {
		case "list flowtables":
			_, err := io.WriteString(cmd.Stdout, s.flow)
			return err
		case "list tables netdev":
			if s.fail == "nft" {
				return fail
			}
			if s.table != "" {
				_, _ = io.WriteString(cmd.Stdout, "table netdev capybara_limits\n")
			}
			return nil
		case "-n list table netdev capybara_limits":
			if s.table == "" || s.fail == "nft" {
				return fail
			}
			_, err := io.WriteString(cmd.Stdout, s.table)
			return err
		case "--check -f -":
			s.checks++
			if s.fail == "check" {
				return fail
			}
			return nil
		case "-f -":
			s.apply++
			if s.fail == "apply" && s.apply == 1 {
				return fail
			}
			data, err := io.ReadAll(cmd.Stdin)
			if err != nil || !strings.HasPrefix(string(data), "destroy table netdev capybara_limits\n") {
				t.Fatal("unexpected nft transaction")
			}
			s.table = strings.SplitN(string(data), "\n", 2)[1]
			if s.fail == "verify" && s.apply == 1 {
				s.table = strings.ReplaceAll(s.table, "jump up", "accept")
			}
			return nil
		}
		t.Fatalf("unexpected nft arguments: %v", cmd.Args)
		return nil
	}
	return c
}

func TestLimitsLifecycle(t *testing.T) {
	s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan", "br-lan"}}}
	c := s.client(t)
	ctx := t.Context()
	update := func(row DeviceLimit) {
		t.Helper()
		if err := c.SetDeviceLimit(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	check := func(active, offloading bool) {
		t.Helper()
		got, err := c.DeviceLimits(ctx)
		if err != nil || got.Active != active || got.Offloading != offloading || got.Limits == nil || !slices.Equal(got.Limits, s.rows) {
			t.Fatalf("status: %+v, %v", got, err)
		}
	}
	refresh := func() {
		t.Helper()
		if err := c.RefreshDeviceLimits(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check(true, false)
	first := DeviceLimit{MAC: limitedMAC, Upload: 200, Download: 800}
	update(first)
	check(true, false)
	update(first)
	refresh()
	if s.apply != 1 || s.checks != 1 || s.writes != 1 {
		t.Fatalf("unnecessary reset: apply=%d, checks=%d, UCI=%d", s.apply, s.checks, s.writes)
	}
	s.net.Devices = []string{"br-lan", "br-cb-local"}
	s.net.Offloading = true
	check(false, true)
	refresh()
	check(true, true)
	if s.apply != 2 || s.writes != 1 {
		t.Fatal("expected rules-only refresh")
	}
	s.flow = "table inet fw4 { flowtable ft { } }"
	s.net.Offloading = false
	check(true, true)
	update(DeviceLimit{MAC: limitedMAC, Download: 600})
	if strings.Contains(s.table, "ether saddr") || !strings.Contains(s.table, "75000 bytes/second") {
		t.Fatal("expected download-only limit")
	}
	update(DeviceLimit{MAC: limitedMAC})
	if s.table != "" || len(s.rows) != 0 {
		t.Fatal("stale limits after deletion")
	}
	check(true, true)
}

func TestLimitsStartupCleanup(t *testing.T) {
	initial, err := makeLimitRules([]DeviceLimit{{MAC: limitedMAC, Upload: 500}}, []string{"br-lan"})
	if err != nil {
		t.Fatal(err)
	}
	s := mockLimitSystem{table: initial.script}
	c := s.client(t)
	if err := c.RefreshDeviceLimits(t.Context()); err != nil || s.apply != 1 || s.table != "" {
		t.Fatalf("cleanup: %v", err)
	}
	before := s.commands
	if err := c.RefreshDeviceLimits(t.Context()); err != nil || before != s.commands {
		t.Fatalf("idle refresh: %v", err)
	}
}

func TestLimitFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		want   error
		writes int
	}{
		{"check", ErrLimitUnavailable, 0}, {"nft", ErrLimitUnavailable, 0}, {"missing LAN", ErrLimitUnavailable, 0},
		{"foreign table", ErrLimitUnavailable, 0}, {"uci", errUnavailable, 0},
		{"apply", ErrLimitUnavailable, 2}, {"verify", ErrLimitUnavailable, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := DeviceLimit{MAC: limitedMAC, Download: 1000}
			s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}, fail: tc.name, rows: []DeviceLimit{original}}
			old, _ := makeLimitRules(s.rows, s.net.Devices)
			s.table = old.script
			switch tc.name {
			case "foreign table":
				s.table = "table netdev capybara_limits { chain other {} }"
			case "missing LAN":
				s.net.Devices = nil
			}
			c := s.client(t)
			err := c.SetDeviceLimit(t.Context(), DeviceLimit{MAC: limitedMAC, Upload: 800})
			if !errors.Is(err, tc.want) || s.writes != tc.writes || !slices.Equal(s.rows, []DeviceLimit{original}) {
				t.Fatalf("err=%v writes=%d rows=%v", err, s.writes, s.rows)
			}
			if tc.writes > 0 && !old.active(s.table) {
				t.Fatal("kernel rules not restored")
			}
			if tc.writes == 0 && s.apply > 0 {
				t.Fatal("applied without validation")
			}
		})
	}
}

func TestDeviceLimitBounds(t *testing.T) {
	c := testClient(t)
	for _, row := range []DeviceLimit{{}, {MAC: "02:00:00:00:00:AA"}, {MAC: "01:00:00:00:00:01"}, {MAC: limitedMAC, Upload: -1}, {MAC: limitedMAC, Download: 10_000_001}} {
		if ValidDeviceLimit(row) || c.SetDeviceLimit(t.Context(), row) != ErrInvalidLimit {
			t.Fatalf("invalid accepted: %+v", row)
		}
	}
	s := mockLimitSystem{}
	for i := range MaxDeviceLimits {
		s.rows = append(s.rows, DeviceLimit{MAC: fmt.Sprintf("02:01:00:00:00:%02x", i), Upload: 1})
	}
	if err := s.client(t).SetDeviceLimit(t.Context(), DeviceLimit{MAC: limitedMAC, Download: 1}); err != ErrInvalidLimit {
		t.Fatal(err)
	}
	limitWrites <- struct{}{}
	defer func() { <-limitWrites }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.DeviceLimits(ctx); err != context.Canceled {
		t.Fatal(err)
	}
	if err := c.RefreshDeviceLimits(ctx); err != context.Canceled {
		t.Fatal(err)
	}
}
