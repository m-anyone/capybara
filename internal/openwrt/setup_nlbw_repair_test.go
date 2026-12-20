package openwrt

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

const (
	commitNLBW      = nlbwPath + " -c commit"
	readNLBWCurrent = nlbwPath + " -c json -g mac -o mac"
)

// UCI 已经提交后重启失败, 旧进程仍能通过相同的套接字返回本月 12 GB.
func TestSetupNLBWRetryMonthlyProcess(t *testing.T) {
	f := fakeNLBW{t: t, files: nlbwFiles(), interval: "1", fail: nlbwService + " restart"}
	f.installed()
	c, ctx := f.client(), t.Context()
	if err := c.SetupTraffic(ctx, "monthly"); !errors.Is(err, ErrTrafficStart) || !dailyInterval(f.interval) || f.active.Interval != "1" {
		t.Fatalf("first attempt: err=%v, status=%+v", err, f)
	}
	f.fail, f.calls = "", nil
	if daily, err := c.TrafficDaily(ctx); daily || !errors.Is(err, ErrNLBWMismatch) || !slices.Equal(f.calls, []string{"status"}) {
		t.Fatal("old process accepted", daily, err, f.calls)
	}
	if days, err := c.TrafficFiles(ctx); days.Days != nil || !errors.Is(err, ErrNLBWMismatch) {
		t.Fatal("mixed archive directory", days, err)
	}
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == nlbwPath && cmd.Args[2] == "json" && f.active.Interval == "1" {
			_, err := io.WriteString(cmd.Stdout, `{"columns":["mac","tx_bytes","rx_bytes"],"data":[["02:01:02:03:04:05",0,12000000000]]}`)
			return err
		}
		return f.run(cmd)
	}
	for _, day := range []string{"", "2026-12-01"} {
		if got, err := c.TrafficDay(ctx, day); got != nil || !errors.Is(err, ErrNLBWMismatch) {
			t.Fatal("stale monthly data", got, err)
		}
	}
	f.calls = nil
	if err := c.SetupTraffic(ctx, "monthly"); err != ErrTrafficSetupChanged || !slices.Equal(f.calls, []string{"status"}) {
		t.Fatal("stale migration retry", err, f.calls)
	}
	f.calls = nil
	want := []string{"status", commitNLBW, nlbwService + " enable", nlbwService + " restart", "status", readNLBWCurrent, "status"}
	if err := c.SetupTraffic(ctx, "mismatch"); err != nil || !slices.Equal(f.calls, want) || f.active.Dir != testDirectory || f.active.Interval != testInterval {
		t.Fatalf("retry: err=%v, calls=%v, active=%+v", err, f.calls, f.active)
	}
}

func TestSetupNLBWRepair(t *testing.T) {
	for _, tc := range []struct {
		name, oldDir, oldInterval, fail string
		want                            error
	}{
		{"old directory", "/mnt/old", "2024-02-29/1", "", nil},
		{"different daily interval", "/mnt/daily", testInterval, "", nil},
		{"old monthly directory", "/mnt/daily", "1", "", nil},
		{"save failed", "/mnt/old", "1", commitNLBW, ErrTrafficConfig},
		{"status unavailable", "/mnt/old", "1", "status", ErrTrafficConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fakeNLBW{t: t, files: nlbwFiles(), interval: "2024-02-29/1", dir: "/mnt/daily", fail: tc.fail,
				active: matchingNLBW(tc.oldDir, tc.oldInterval).Active}
			f.installed()
			if err := f.client().SetupTraffic(t.Context(), "mismatch"); !errors.Is(err, tc.want) {
				t.Fatalf("err=%v calls=%v", err, f.calls)
			}
			if tc.want != nil {
				if f.calls[len(f.calls)-1] != tc.fail || len(f.calls) > 2 || f.active.Dir != tc.oldDir {
					t.Fatal("changed service after failure", f.calls)
				}
				return
			}
			wantDir := "/mnt/daily"
			changeDir := tc.oldDir == wantDir && tc.oldInterval == "1"
			if changeDir {
				wantDir = testDirectory
			}
			if f.calls[1] != commitNLBW || slices.Contains(f.calls, "configure") != changeDir ||
				f.active.Dir != wantDir || f.active.Interval != "2024-02-29/1" {
				t.Fatalf("wrong configuration: %+v, calls=%v", f.active, f.calls)
			}
		})
	}
}

func TestSetupNLBWWaitForHandover(t *testing.T) {
	for _, succeed := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := fakeNLBW{t: t, files: nlbwFiles(), interval: testInterval, dir: testDirectory, ignoredStart: true,
				active: matchingNLBW("/mnt/old", "1").Active}
			f.installed()
			c := f.client()
			start := time.Now()
			ctx, cancel := context.WithTimeout(t.Context(), 1100*time.Millisecond)
			defer cancel()
			c.run = func(cmd *exec.Cmd) error {
				if succeed && time.Since(start) >= 500*time.Millisecond {
					f.active = matchingNLBW(testDirectory, testInterval).Active
				}
				return f.run(cmd)
			}
			err := c.SetupTraffic(ctx, "mismatch")
			if succeed && (err != nil || time.Since(start) < 500*time.Millisecond || !slices.Contains(f.calls, readNLBWCurrent)) {
				t.Fatal("handover", err, f.calls)
			}
			if !succeed && (!errors.Is(err, ErrNLBWMismatch) || slices.Contains(f.calls, readNLBWCurrent)) {
				t.Fatal("timed out waiting for new instance", err, f.calls)
			}
		})
	}
}

func TestSetupNLBWEnableExistingDaily(t *testing.T) {
	f := fakeNLBW{t: t, files: nlbwFiles(), interval: testInterval, disabled: true}
	f.installed()
	want := []string{"status", readNLBWCurrent, "status", nlbwService + " enabled", nlbwService + " enable"}
	if err := f.client().SetupTraffic(t.Context(), "stopped"); err != nil || f.disabled || !slices.Equal(f.calls, want) {
		t.Fatal(err, f.calls)
	}
}
