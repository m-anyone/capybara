package openwrt

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// 真正提交临时 UCI, 同时隔离候选目录, 验证迁移对原归档和用户配置的保护.
func TestConfigureNLBWUCI(t *testing.T) {
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	for _, tc := range []struct {
		name, old, occupied, want, stale string
		keepDaily                        bool
	}{
		{"monthly", "old", "", "data", "", false},
		{"monthly process in daily directory", "data", "", "daily", "", true},
		{"existing archive", "old", "data", "daily", "", false},
		{"both occupied", "data", "daily", "", "", true},
		{"changed directory", "old", "", "", "directory", false},
		{"changed interval", "old", "", "", "interval", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, sub := range []string{"delta", "overlay", tc.old, tc.occupied} {
				if sub == "" {
					continue
				}
				if err := os.Mkdir(dir+"/"+sub, 0700); err != nil {
					t.Fatal(err)
				}
			}
			archive := dir + "/" + tc.old + "/20240101.db"
			if err := os.WriteFile(archive, []byte("history"), 0600); err != nil {
				t.Fatal(err)
			}
			status := nlbwRuntime{Dir: dir + "/" + tc.old, Interval: "1"}
			if tc.keepDaily {
				status.Interval = "2024-02-29/1"
			}
			raw := fmt.Sprintf(`config nlbwmon 'main'
 option database_directory '%s/'
 option database_interval '%s'
 option database_generations '12'
 option commit_interval '15m'
 option refresh_interval '5s'
 list local_network '192.168.40.0/24'
`, status.Dir, status.Interval)
			path := dir + "/nlbwmon"
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			// 模拟读取状态后管理员修改了磁盘配置.
			switch tc.stale {
			case "directory":
				status.Dir = dir + "/previous"
			case "interval":
				status.Interval = "2021-01-01/1"
			}

			isolate := strings.NewReplacer(
				"uci.cursor()", fmt.Sprintf("uci.cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay"),
				"/etc/config/", dir+"/", "/etc/nlbwmon-data", dir+"/data", "/etc/nlbwmon-daily", dir+"/daily",
			)
			c := &Client{run: func(cmd *exec.Cmd) error {
				if cmd.Path != "/usr/bin/ucode" || !slices.Equal(cmd.Args, []string{cmd.Path, "-e", nlbwConfigureCode}) {
					t.Fatal("unexpected setup command")
				}
				script := isolate.Replace(cmd.Args[2])
				if strings.Contains(script, "/etc/") || strings.Contains(script, "cursor()") {
					t.Fatal("expected isolated UCI and archive directories")
				}
				cmd.Path, cmd.Args[2], cmd.Stderr = bin, script, os.Stderr
				return cmd.Run()
			}}
			err := c.configureNLBW(t.Context(), status, tc.keepDaily)
			if history, readErr := os.ReadFile(archive); readErr != nil || string(history) != "history" {
				t.Fatalf("changed archive: %v", readErr)
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.want == "" {
				if err != ErrTrafficConfig || string(data) != raw {
					t.Fatalf("expected unchanged configuration, got %s (%v)", data, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			interval, commit, refresh := "2020-01-01/1", "1h", "2s"
			if tc.keepDaily {
				interval, commit, refresh = status.Interval, "15m", "5s"
			}
			for key, value := range map[string]string{
				"database_interval": interval, "database_directory": dir + "/" + tc.want, "database_generations": "0",
				"commit_interval": commit, "refresh_interval": refresh, "local_network": "192.168.40.0/24",
			} {
				if !strings.Contains(string(data), key+" '"+value+"'") {
					t.Errorf("expected %s=%s in %s", key, value, data)
				}
			}
		})
	}
}
