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
	"testing/fstest"
	"time"
)

// 所有命令和文件状态均由测试提供. 通过执行序列检查安装参数和重复调用.
type fakeNLBW struct {
	t                            *testing.T
	files                        fstest.MapFS
	interval, dir                string
	active                       *nlbwInstance
	disabled                     bool
	fail                         string
	calls                        []string
	ignoredInstall, ignoredStart bool
	missingIndex                 bool
}

func (f *fakeNLBW) client() *Client {
	if f.dir == "" {
		f.dir = "/var/lib/nlbwmon"
	}
	if f.active == nil && f.files["var/run/nlbwmon.sock"] != nil {
		f.active = matchingNLBW(f.dir, f.interval).Active
	}
	return &Client{stat: nlbwStat(f.files), run: f.run}
}

func (f *fakeNLBW) installed() {
	for _, path := range []string{"usr/sbin/nlbw", "usr/sbin/nlbwmon", "etc/init.d/nlbwmon"} {
		f.files[path] = &fstest.MapFile{Mode: 0755}
	}
}

func (f *fakeNLBW) run(cmd *exec.Cmd) error {
	f.t.Helper()
	op := strings.Join(cmd.Args, " ")
	switch op {
	case "/usr/bin/ucode -e " + nlbwRuntimeCode:
		op = "status"
	case "/usr/bin/ucode -e " + nlbwConfigureCode:
		op = "configure"
	}
	f.calls = append(f.calls, op)
	if op == f.fail {
		return errors.New("command failed")
	}
	switch op {
	case "/usr/bin/apk update", "/bin/opkg update", "/usr/sbin/nlbw -c commit":
	case nlbwService + " enabled":
		if f.disabled {
			return errors.New("disabled")
		}
	case nlbwService + " enable":
		f.disabled = false
	case "/usr/bin/apk add nlbwmon", "/bin/opkg install nlbwmon":
		if f.missingIndex {
			f.missingIndex = false
			return errors.New("missing index")
		}
		if !f.ignoredInstall {
			f.installed()
		}
	case "status":
		return json.NewEncoder(cmd.Stdout).Encode(nlbwRuntime{Dir: f.dir, Interval: f.interval, Active: f.active, Stopped: f.active == nil})
	case "configure":
		var in struct {
			Interval, Dir string
			KeepDaily     bool
		}
		if err := json.NewDecoder(cmd.Stdin).Decode(&in); err != nil || in.Interval != f.interval || in.Dir != f.dir {
			f.t.Fatalf("unexpected config: %+v, %v", in, err)
		}
		if !in.KeepDaily {
			f.interval = testInterval
		}
		f.dir = testDirectory
		if in.Dir == testDirectory {
			f.dir = "/etc/nlbwmon-daily"
		}
	case nlbwService + " start", nlbwService + " restart":
		if !f.ignoredStart {
			f.active = matchingNLBW(f.dir, f.interval).Active
			f.files["var/run/nlbwmon.sock"] = nlbwFiles()["var/run/nlbwmon.sock"]
		}
	case "/usr/sbin/nlbw -c json -g mac -o mac":
		_, err := io.WriteString(cmd.Stdout, `{"columns":["mac","tx_bytes","rx_bytes"],"data":[]}`)
		return err
	default:
		f.t.Fatalf("unexpected command %q", op)
	}
	return nil
}

func TestSetupNLBWInstall(t *testing.T) {
	for _, tc := range []struct {
		manager string
		update  bool
		want    []string
	}{
		{"usr/bin/apk", false, []string{"/usr/bin/apk add nlbwmon"}},
		{"usr/bin/apk", true, []string{"/usr/bin/apk add nlbwmon", "/usr/bin/apk update", "/usr/bin/apk add nlbwmon"}},
		{"bin/opkg", false, []string{"/bin/opkg update", "/bin/opkg install nlbwmon"}},
	} {
		f := fakeNLBW{t: t, files: fstest.MapFS{tc.manager: {Mode: 0755}}, interval: "1", missingIndex: tc.update}
		c := f.client()
		if err := c.SetupTraffic(t.Context(), "missing"); err != nil {
			t.Fatal(err)
		}
		want := append(tc.want, "status", "configure", nlbwService+" enable", nlbwService+" restart",
			"status", "/usr/sbin/nlbw -c json -g mac -o mac", "status")
		if !slices.Equal(f.calls, want) {
			t.Fatalf("got %v, want %v", f.calls, want)
		}
		f.calls = nil
		if err := c.SetupTraffic(t.Context(), "missing"); err != nil || !slices.Equal(f.calls, []string{"status", want[len(want)-2], "status", nlbwService + " enabled"}) {
			t.Fatalf("repeat: %v, %v", f.calls, err)
		}
	}
}

func TestSetupNLBWExisting(t *testing.T) {
	f := fakeNLBW{t: t, files: nlbwFiles(), interval: "1"}
	f.installed()
	c := f.client()
	if err := c.SetupTraffic(t.Context(), "monthly"); err != nil || len(f.calls) < 3 || f.calls[1] != "/usr/sbin/nlbw -c commit" ||
		f.calls[2] != "configure" || !slices.Contains(f.calls, nlbwService+" restart") {
		t.Fatalf("monthly: %v, %v", f.calls, err)
	}
	f.calls = nil
	f.interval = "2025-08-18/1"
	f.active = nil
	delete(f.files, "var/run/nlbwmon.sock")
	if err := c.SetupTraffic(t.Context(), "stopped"); err != nil || f.interval != "2025-08-18/1" ||
		!slices.Contains(f.calls, nlbwService+" enable") || !slices.Contains(f.calls, nlbwService+" start") {
		t.Fatalf("daily: %v, %v", f.calls, err)
	}
}

func TestSetupNLBWErrors(t *testing.T) {
	for _, tc := range []struct {
		op   string
		want error
	}{
		{"/bin/opkg update", ErrPackageInstall}, {"/bin/opkg install nlbwmon", ErrPackageInstall},
		{"status", ErrTrafficConfig}, {"configure", ErrTrafficConfig},
		{nlbwService + " enable", ErrTrafficStart}, {nlbwService + " restart", ErrTrafficStart},
	} {
		f := fakeNLBW{t: t, files: fstest.MapFS{"bin/opkg": {Mode: 0755}}, interval: "1", fail: tc.op}
		if err := f.client().SetupTraffic(t.Context(), "missing"); err != tc.want || f.calls[len(f.calls)-1] != tc.op {
			t.Errorf("failure at %s: %v, calls %v", tc.op, err, f.calls)
		}
	}
	f := fakeNLBW{t: t, files: fstest.MapFS{"usr/bin/apk": {Mode: 0755}}, interval: "1", ignoredInstall: true}
	if err := f.client().SetupTraffic(t.Context(), "missing"); err != ErrPackageInstall {
		t.Fatalf("missing binary: %v", err)
	}
	f.installed()
	f.ignoredStart = true
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := f.client().SetupTraffic(ctx, "monthly"); err != ErrTrafficStart {
		t.Fatalf("startup failed: %v", err)
	}
	// 已配置成功的任务重试时, 只需重新启动服务.
	f.ignoredStart = false
	f.calls = nil
	if err := f.client().SetupTraffic(t.Context(), "stopped"); err != nil || slices.Contains(f.calls, "configure") {
		t.Fatalf("retry: %v, %v", f.calls, err)
	}
}

func TestSetupNLBWChanged(t *testing.T) {
	for _, state := range []string{"missing", "stopped", "monthly", "mismatch", "socket"} {
		for _, expected := range []string{"missing", "stopped", "monthly", "mismatch"} {
			if state == expected || state == "socket" && expected == "stopped" {
				continue
			}
			f := fakeNLBW{t: t, files: nlbwFiles(), interval: testInterval}
			f.installed()
			want := []string{"status"}
			switch state {
			case "missing":
				f.files = fstest.MapFS{"usr/bin/apk": {Mode: 0755}}
				want = nil
			case "monthly":
				f.interval = "1"
			case "mismatch":
				f.active = matchingNLBW("/mnt/old", "1").Active
			case "socket":
				f.active = matchingNLBW("/var/lib/nlbwmon", testInterval).Active
				fallthrough
			case "stopped":
				delete(f.files, "var/run/nlbwmon.sock")
			}
			if err := f.client().SetupTraffic(t.Context(), expected); err != ErrTrafficSetupChanged || !slices.Equal(f.calls, want) {
				t.Errorf("expected %s, now %s: %v, calls=%v", expected, state, err, f.calls)
			}
		}
	}
}

func TestSetupNLBWConcurrent(t *testing.T) {
	f := fakeNLBW{t: t, files: fstest.MapFS{"usr/bin/apk": {Mode: 0755}}, interval: "1"}
	c := f.client()
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- c.SetupTraffic(t.Context(), "missing") }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	var writes int
	for _, op := range f.calls {
		if op == "configure" || op == "/usr/bin/apk add nlbwmon" {
			writes++
		}
	}
	if writes != 2 {
		t.Fatalf("duplicate setup: %v", f.calls)
	}
}

func TestTrafficUnresponsive(t *testing.T) {
	c := &Client{run: func(*exec.Cmd) error { return context.DeadlineExceeded }}
	if _, err := c.TrafficDay(t.Context(), ""); err != ErrNLBWStopped {
		t.Fatalf("unresponsive: %v", err)
	}
	if _, err := c.TrafficDay(t.Context(), "2026-12-18"); err != context.DeadlineExceeded {
		t.Fatalf("archive: %v", err)
	}
}
