package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestNLBWCommitTraffic(t *testing.T) {
	const day = "2024-02-29"
	mac := strings.ToLower(checkpointTestMAC)
	raw := checkpointTestData(t, Traffic{Download: 10})
	dir, _ := writeDailyFile(t, "20240229.db.gz", gzipDailyFile(t, raw))
	if !persistentTrafficFS(dir) {
		t.Skip("requires a persistent filesystem")
	}
	for _, tc := range []struct {
		name   string
		writes int
	}{
		{"ok", 1}, {"stale", 1}, {"command", 1}, {"restart", 1}, {"switched", 1},
		{"monthly", 0}, {"relative", 0}, {"pid", 0}, {"invalid day", 0}, {"invalid mac", 0}, {"canceled", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := testClient(t)
			status := nlbwInstance{Dir: dir + "/", Interval: "2020-01-01/1", PID: 77}
			writes, queries := 0, 0
			c.run = func(cmd *exec.Cmd) error {
				switch {
				case slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", nlbwRuntimeCode}):
					queries++
					return json.NewEncoder(cmd.Stdout).Encode(nlbwRuntime{Dir: dir, Interval: "2020-01-01/1", Active: &status})
				case slices.Equal(cmd.Args, []string{nlbwPath, "-c", "commit"}):
					if queries != 1 {
						t.Fatal("expected preflight")
					}
					writes++
					switch tc.name {
					case "command":
						return errors.New("commit failed")
					case "restart":
						status.PID++
					case "switched":
						status.Interval = "2020-02-01/1"
					}
					return nil
				}
				t.Fatal("unexpected command")
				return nil
			}
			date, addr := day, mac
			want := Traffic{Upload: 5, Download: 15}
			switch tc.name {
			case "invalid day":
				date = "../yesterday"
			case "invalid mac":
				addr = "invalid"
			case "monthly":
				status.Interval = "1"
			case "relative":
				status.Dir = "data"
			case "pid":
				status.PID = 0
			case "canceled":
				cancel()
			case "stale":
				want.Download = 18
			}
			err := c.CommitTraffic(ctx, date, addr, want)
			if writes != tc.writes || (err == nil) != (tc.name == "ok") || (err == nil && queries != 2) {
				t.Fatalf("writes=%d queries=%d err=%v", writes, queries, err)
			}
		})
	}
}

func TestNLBWCheckpointRejectsTemporaryStorage(t *testing.T) {
	dir := t.TempDir()
	if persistentTrafficFS(dir) {
		t.Skip("requires a temporary filesystem")
	}
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		if !slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", nlbwRuntimeCode}) {
			t.Fatal("unexpected write")
		}
		return json.NewEncoder(cmd.Stdout).Encode(matchingNLBW(dir, testInterval))
	}
	err := c.CommitTraffic(t.Context(), "2024-02-29", strings.ToLower(checkpointTestMAC), Traffic{})
	if !errors.Is(err, ErrTrafficConfig) {
		t.Fatal("accepted volatile storage", err)
	}
}
