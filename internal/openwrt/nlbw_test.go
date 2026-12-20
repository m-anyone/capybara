package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func nlbwFiles() fstest.MapFS {
	return fstest.MapFS{
		"usr/sbin/nlbw":        {Mode: 0755},
		"var/run/nlbwmon.sock": {Mode: os.ModeSocket | 0600},
	}
}

func nlbwStat(files fstest.MapFS) func(string) (os.FileInfo, error) {
	return func(path string) (os.FileInfo, error) {
		return files.Stat(strings.TrimPrefix(path, "/"))
	}
}

const testInterval = "2020-01-01/1"
const testDirectory = "/etc/nlbwmon-data"

func matchingNLBW(dir, interval string) nlbwRuntime {
	return nlbwRuntime{Dir: dir, Interval: interval, Active: &nlbwInstance{Dir: dir, Interval: interval, PID: 77}}
}

func runtimeClient(t *testing.T, status nlbwRuntime) *Client {
	t.Helper()
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	return nlbwClient(t, string(data), "/usr/bin/ucode", "-e", nlbwRuntimeCode)
}

func nlbwClient(t *testing.T, output string, want ...string) *Client {
	t.Helper()
	return &Client{stat: nlbwStat(nlbwFiles()), run: func(cmd *exec.Cmd) error {
		t.Helper()
		if len(want) > 0 && want[0] == nlbwPath && slices.Equal(cmd.Args, []string{"/usr/bin/ucode", "-e", nlbwRuntimeCode}) {
			return json.NewEncoder(cmd.Stdout).Encode(matchingNLBW(testDirectory, testInterval))
		}
		if !slices.Equal(cmd.Args, want) {
			t.Fatalf("command %q, want %q", cmd.Args, want)
		}
		_, err := io.WriteString(cmd.Stdout, output)
		return err
	}}
}

func TestTrafficDay(t *testing.T) {
	args := []string{"/usr/sbin/nlbw", "-c", "json", "-g", "mac", "-o", "mac"}
	if _, err := nlbwClient(t, "broken", args...).TrafficDay(t.Context(), ""); err != ErrInvalidTrafficSample {
		t.Fatal(err)
	}
	const empty = `{"columns":["mac","conns","rx_bytes","rx_pkts","tx_bytes","tx_pkts"],"data":[]}`
	if got, err := nlbwClient(t, empty, args...).TrafficDay(t.Context(), ""); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("current: %v, %v", got, err)
	}
	// 调换列顺序, 同 MAC 含多行. 未识别的 MAC 与空 MAC 跳过.
	const archive = `{"columns":["tx_bytes","mac","rx_bytes"],"data":[
		[9007199254740993,"02:AB:CD:EF:12:34",7],
		[1,"02:ab:cd:ef:12:34",23],
		[0,"02:11:22:33:44:55",5],
		[1,"00:00:00:00:00:00",2],
		[1,"unknown",2],[1,null,2]
	]}`
	args = append(args, "-t", "2024-02-29")
	got, err := nlbwClient(t, archive, args...).TrafficDay(t.Context(), "2024-02-29")
	if err != nil || len(got) != 2 || got["02:ab:cd:ef:12:34"] != (Traffic{Upload: 9007199254740994, Download: 30}) ||
		got["02:11:22:33:44:55"] != (Traffic{Download: 5}) {
		t.Fatalf("archive: %v, %v", got, err)
	}
	for _, day := range []string{"20240229", "2026-02-29", "2026-01-02 ", "-t", "../../etc/config"} {
		if _, err := nlbwClient(t, "").TrafficDay(t.Context(), day); err != errResponse {
			t.Errorf("invalid day %q: %v", day, err)
		}
	}
}

func TestTrafficInvalidData(t *testing.T) {
	const header = `{"columns":["mac","rx_bytes","tx_bytes"],"data":`
	const row = `["02:11:22:33:44:55",`
	for _, raw := range []string{
		`{}`, `{"columns":["mac"],"data":[]}`, header + `null}`, header + `[[]]}`,
		header + `[` + row + `1,null]]}`, header + `[` + row + `-1,0]]}`, header + `[` + row + `1,2.5]]}`,
		header + `[` + row + `1,18446744073709551615],` + row + `0,1]]}`,
	} {
		if _, err := parseNLBW([]byte(raw)); err != errResponse {
			t.Errorf("invalid snapshot %s: %v", raw, err)
		}
	}
}

func TestTrafficDaily(t *testing.T) {
	for interval, want := range map[string]bool{
		"2020-01-01/1\n": true, "2024-02-29/1": true, "1": false, "": false,
		"2026-02-29/1": false, "2026-01-01/10": false, "2026-01-01/1/1": false,
		"1999-01-01/1": false, "3001-01-01/1": false,
	} {
		if got := dailyInterval(interval); got != want {
			t.Errorf("interval %q: %v", interval, got)
		}
		if interval == "" {
			interval = "1" // 默认月度周期
		}
		c := runtimeClient(t, matchingNLBW(testDirectory, interval))
		if got, err := c.TrafficDaily(t.Context()); err != nil || got != want {
			t.Errorf("%q: %v, %v", interval, got, err)
		}
	}
}

func TestTrafficAvailability(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(fstest.MapFS)
		want   error
	}{
		{"missing", func(f fstest.MapFS) { clear(f) }, ErrNLBWMissing},
		{"not executable", func(f fstest.MapFS) { f["usr/sbin/nlbw"].Mode = 0644 }, errUnavailable},
		{"not started", func(f fstest.MapFS) { delete(f, "var/run/nlbwmon.sock") }, ErrNLBWStopped},
		{"invalid socket", func(f fstest.MapFS) { f["var/run/nlbwmon.sock"].Mode = 0600 }, errUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := nlbwFiles()
			tc.change(files)
			c := runtimeClient(t, matchingNLBW(testDirectory, testInterval))
			c.stat = nlbwStat(files)
			if daily, err := c.TrafficDaily(t.Context()); daily || !errors.Is(err, tc.want) {
				t.Fatalf("daily = %v, err = %v", daily, err)
			}
		})
	}
	// 月度配置与服务停止同时出现时, 引导用户一次完成按日配置和启动.
	files := nlbwFiles()
	delete(files, "var/run/nlbwmon.sock")
	monthly := runtimeClient(t, nlbwRuntime{Dir: testDirectory, Interval: "1", Stopped: true})
	monthly.stat = nlbwStat(files)
	if daily, err := monthly.TrafficDaily(t.Context()); daily || err != nil {
		t.Fatalf("monthly offline: %v, %v", daily, err)
	}
	c := &Client{run: func(*exec.Cmd) error { return os.ErrNotExist }}
	if _, err := c.TrafficDay(t.Context(), ""); !errors.Is(err, ErrNLBWMissing) {
		t.Fatalf("removed during query: %v", err)
	}
}

func TestTrafficDays(t *testing.T) {
	dir := t.TempDir()
	get := func(path string) ([]string, error) {
		c := runtimeClient(t, matchingNLBW(path, testInterval))
		files, err := c.TrafficFiles(t.Context())
		return files.Days, err
	}
	for _, path := range []string{"/", "relative", "/etc/../tmp", "/etc\n/nlbwmon"} {
		if _, err := get(path); err != errResponse {
			t.Errorf("invalid path %q: %v", path, err)
		}
	}
	if days, err := get(filepath.Join(dir, "missing")); err != nil || days == nil || len(days) != 0 {
		t.Fatalf("initial: %v, %v", days, err)
	}
	// 日期中间有缺口. 同一日期的压缩归档和原始归档只统计一次.
	for _, name := range []string{
		"20261218.db.gz", "20261215.db", "20261215.db.gz", "20240229.db",
		"20260101.db.tmp", "20260229.db", "2026-12-16.db", "20261214.db.gz.bak",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "20261217.db"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("20261215.db", filepath.Join(dir, "20261219.db")); err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-12-18", "2026-12-15", "2024-02-29"}
	if got, err := get(dir + "/"); err != nil || !slices.Equal(got, want) {
		t.Fatalf("days: %v, %v", got, err)
	}
}

func TestTrafficErrors(t *testing.T) {
	c := &Client{stat: nlbwStat(nlbwFiles()), run: func(*exec.Cmd) error { return errors.New("sensitive details") }}
	if _, err := c.TrafficDaily(t.Context()); err != errUnavailable {
		t.Fatal(err)
	}
	if _, err := c.TrafficFiles(t.Context()); err != errUnavailable {
		t.Fatal(err)
	}
	if _, err := c.TrafficDay(t.Context(), ""); err != errUnavailable {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.TrafficDay(ctx, ""); err != context.Canceled {
		t.Fatal(err)
	}
	c = nlbwClient(t, strings.Repeat("x", maxResponse+1), "/usr/sbin/nlbw", "-c", "json", "-g", "mac", "-o", "mac")
	if _, err := c.TrafficDay(t.Context(), ""); err != errResponse {
		t.Fatal(err)
	}
}
