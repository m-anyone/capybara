package openwrt

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestReplaceImportHostname(t *testing.T) {
	for _, tc := range []struct {
		name, live, want     string
		conflict, edit, fail bool
		wantErr              error
	}{
		{"rollback", "imported", "original", false, false, false, nil},
		{"kernel already restored", "original", "original", false, false, false, nil},
		{"SSH edit", "newer", "newer", false, false, false, ErrImportConflict},
		{"LuCI edit", "imported", "imported", true, false, false, ErrImportConflict},
		{"edit during commit", "imported", "newer", false, true, false, ErrImportConflict},
		{"commit interrupted", "imported", "imported", false, false, true, errUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := hostnameFile(t, tc.live)
			c := testClient(t)
			called := false
			c.run = func(cmd *exec.Cmd) error {
				called = true
				var names [2]string
				if cmd.Args[2] != importHostnameCode || json.NewDecoder(cmd.Stdin).Decode(&names) != nil || names != [2]string{"imported", "original"} {
					t.Fatal("unexpected conditional write")
				}
				if tc.fail {
					return errUnavailable
				}
				if tc.edit {
					if err := os.WriteFile(path, []byte("newer\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return json.NewEncoder(cmd.Stdout).Encode(!tc.conflict)
			}
			err := c.replaceImportHostname(t.Context(), "imported", "original", path)
			if !errors.Is(err, tc.wantErr) || called != (tc.live != "newer") {
				t.Fatalf("recovery: err=%v, UCI called=%v", err, called)
			}
			checkHostname(t, path, tc.want)
		})
	}
}

// 在 OpenWrt 上运行正式脚本, 将 UCI 正式配置, 暂存区和内核设备名都指向临时目录.
func isolatedHostnameUCI(t *testing.T) (*Client, string, string) {
	t.Helper()
	binary, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	dir := t.TempDir()
	for _, name := range []string{"delta", "overlay"} {
		if err := os.Mkdir(dir+"/"+name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := hostnameFile(t, "imported")
	config := dir + "/system"
	if err := os.WriteFile(config, []byte("config system 'device'\n option hostname 'imported'\n option timezone 'GMT0'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cursor := fmt.Sprintf("cursor(%q,%q,%q)", dir, dir+"/delta", dir+"/overlay")
	isolate := strings.NewReplacer("cursor()", cursor, "/etc/config/", dir+"/", "/proc/sys/kernel/hostname", path)
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		script := isolate.Replace(cmd.Args[2])
		if strings.Contains(script, "cursor()") || strings.Contains(script, "/etc/") || strings.Contains(script, "/proc/") {
			t.Fatal("expected isolated UCI")
		}
		cmd.Path, cmd.Args[2], cmd.Stderr = binary, script, os.Stderr
		return cmd.Run()
	}
	return c, dir, path
}

func TestReplaceImportHostnameUCI(t *testing.T) {
	c, dir, path := isolatedHostnameUCI(t)
	config := dir + "/system"
	replace := func(expected, next string, want error) {
		t.Helper()
		if err := c.replaceImportHostname(t.Context(), expected, next, path); !errors.Is(err, want) {
			t.Fatalf("replace %s with %s: %v, want %v", expected, next, err, want)
		}
	}
	replace("imported", "original", nil)
	replace("imported", "original", nil)
	checkHostname(t, path, "original")
	// 磁盘的第三种值优先, 即使内核仍显示导入的设备名.
	if err := os.WriteFile(path, []byte("imported\n"), 0600); err != nil {
		t.Fatal(err)
	}
	replace("imported", "other", ErrImportConflict)
	checkHostname(t, path, "imported")
	// 时区处理会调用 system reload. 设备名不一致时先等管理员完成修改.
	zones := [2]zoneSetting{{"", "GMT0"}, {"Asia/Shanghai", "CST-8"}}
	if err := c.runUCIScript(t.Context(), zoneImportWriteCode, zones, nil); !errors.Is(err, errUnavailable) {
		t.Fatalf("timezone update pending hostname edit: %v", err)
	}
	replace("imported", "original", nil)
	if err := c.runUCIScript(t.Context(), zoneImportWriteCode, zones, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/delta/system", []byte("system.device.hostname='staged'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	replace("original", "imported", errUnavailable)
	data, err := os.ReadFile(config)
	if err != nil || !strings.Contains(string(data), "hostname 'original'") || !strings.Contains(string(data), "timezone 'CST-8'") {
		t.Fatalf("saved configuration: %s (%v)", data, err)
	}
}
