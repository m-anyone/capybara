package openwrt

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// 保留真实 UCI 和运行参数解析, 用模拟的 procd 响应独立控制进程状态.
const nlbwRuntimeBus = `
let testInstance = {
    running: true, pid: 42,
    command: ["/usr/sbin/nlbwmon", "-o", "/mnt/stats", "-I", "2020-01-01/1"]
};
let testInstances = {main: testInstance}, queryFailed = false;
let testBus = {
    call: function(obj, method, args) {
        if (obj !== "service" || method !== "list" || args.name !== "nlbwmon")
            die("unexpected ubus query");
        return {nlbwmon: {instances: testInstances}};
    },
    error: function() { return queryFailed ? "query failed" : null; }
};
`

func TestNLBWRuntimeUCI(t *testing.T) {
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	const custom = " option database_directory '/mnt/stats'\n"
	for _, tc := range []struct {
		name, directory, modify string
		want                    error
		staged                  bool
	}{
		{"custom directory", custom, "", nil, false},
		{"default directory", "", `testInstance.command[2] = "/var/lib/nlbwmon";`, nil, false},
		{"trailing slash", custom, `testInstance.command[2] = "/mnt/stats/";`, nil, false},
		{"old monthly process", custom, `testInstance.command[4] = "1";`, ErrNLBWMismatch, false},
		{"old directory", custom, `testInstance.command[2] = "/mnt/old";`, ErrNLBWMismatch, false},
		{"stopped", custom, `testInstance.running = false; testInstance.pid = 0;`, ErrNLBWStopped, false},
		{"empty instances", custom, `testInstances = {};`, ErrNLBWStopped, false},
		{"missing running state", custom, `testInstance.running = null;`, errUnavailable, false},
		{"missing pid", custom, `testInstance.pid = 0;`, errUnavailable, false},
		{"wrong program", custom, `testInstance.command[0] = "/bin/other";`, errUnavailable, false},
		{"multiple instances", custom, `testInstances.extra = testInstance;`, errUnavailable, false},
		{"duplicate interval", custom, `push(testInstance.command, "-I", "1");`, errUnavailable, false},
		{"duplicate directory", custom, `push(testInstance.command, "-o", "/mnt/old");`, errUnavailable, false},
		{"flag as interval", custom, `testInstance.command = ["/usr/sbin/nlbwmon", "-I", "-o", "/mnt/stats"];`, errUnavailable, false},
		{"missing interval value", custom, `pop(testInstance.command);`, errUnavailable, false},
		{"missing interval", custom, `pop(testInstance.command); pop(testInstance.command);`, errUnavailable, false},
		{"missing directory", custom, `testInstance.command = ["/usr/sbin/nlbwmon", "-I", "2020-01-01/1"];`, errUnavailable, false},
		{"query failed", custom, `queryFailed = true; testInstance.command[4] = "1";`, errUnavailable, false},
		{"staged changes", custom, `testInstance.command[4] = "1";`, errUnavailable, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := isolatedNLBWRuntime(t, bin, tc.directory, tc.modify, tc.staged)
			daily, err := c.TrafficDaily(t.Context())
			if daily != (tc.want == nil) || !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got daily=%v err=%v", tc.want, daily, err)
			}
		})
	}
}

func isolatedNLBWRuntime(t *testing.T, bin, directory, modify string, staged bool) *Client {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"delta", "overlay"} {
		if err := os.Mkdir(dir+"/"+sub, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := "config nlbwmon 'main'\n option database_interval '2020-01-01/1'\n" + directory
	if err := os.WriteFile(dir+"/nlbwmon", []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if staged {
		if err := os.WriteFile(dir+"/delta/nlbwmon", []byte("nlbwmon.main.database_interval='1'\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// 仅执行已替换正式配置、暂存目录和 ubus 连接的运行检查脚本.
	isolate := strings.NewReplacer(
		"/etc/config/", dir+"/",
		"uci.cursor()", fmt.Sprintf("uci.cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay"),
		`require("ubus").connect(null, 1)`, "testBus",
	)
	c := &Client{stat: nlbwStat(nlbwFiles())}
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path != "/usr/bin/ucode" || !slices.Equal(cmd.Args, []string{cmd.Path, "-e", nlbwRuntimeCode}) {
			t.Fatal("unexpected runtime command")
		}
		script := isolate.Replace(cmd.Args[2])
		if strings.Contains(script, "/etc/config/") || strings.Contains(script, "cursor()") || strings.Contains(script, `require("ubus")`) {
			t.Fatal("expected isolated UCI and ubus")
		}
		var stderr bytes.Buffer
		cmd.Path, cmd.Args[2], cmd.Stderr = bin, nlbwRuntimeBus+modify+"\n"+script, &stderr
		err := cmd.Run()
		if stderr.Len() != 0 {
			t.Fatalf("ucode: %v %s", err, stderr.String())
		}
		return err
	}
	return c
}

func TestNLBWManagedRetentionUCI(t *testing.T) {
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	for _, tc := range []struct {
		modify  string
		managed bool
	}{
		{`push(testInstance.command, "-G", "0");`, true},
		{`push(testInstance.command, "-G", "30");`, false},
		{`push(testInstance.command, "-G");`, false},
		{`push(testInstance.command, "-G", "0", "-G", "0");`, false},
		{"", false},
	} {
		c := isolatedNLBWRuntime(t, bin, " option database_directory '/mnt/stats'\n option database_generations '0'\n", tc.modify, false)
		active, err := c.activeNLBW(t.Context())
		if err != nil || active.Managed != tc.managed {
			t.Fatal(tc, active, err)
		}
	}
}

func TestTrafficFilesSpace(t *testing.T) {
	dir := t.TempDir()
	c := runtimeClient(t, matchingNLBW(dir, testInterval))
	files, err := c.TrafficFiles(t.Context())
	if err != nil || files.Missing || files.Managed || files.Available == nil || files.Days == nil {
		t.Fatal(files, err)
	}
	c = runtimeClient(t, matchingNLBW(dir+"/missing", testInterval))
	files, err = c.TrafficFiles(t.Context())
	if err != nil || !files.Missing || files.Available != nil || files.Days == nil {
		t.Fatal(files, err)
	}
}
