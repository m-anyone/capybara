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

// 用真实 ucode 和私有 UCI 目录验证时区写入及回滚. cron 和 system 服务命令由测试接管.
func timezoneUCIClient(t *testing.T) (*testCron, string, string) {
	t.Helper()
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	s, _, _ := testZoneCron(t)
	c := s.client
	root := t.TempDir()
	for _, part := range []string{"overlay", "delta"} {
		if err := os.Mkdir(root+"/"+part, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := root + "/system"
	if err := os.WriteFile(config, []byte("config system 'core'\n option hostname 'Test'\n option zonename 'Asia/Shanghai'\n option timezone 'CST-8'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tz := root + "/TZ"
	if err := os.WriteFile(tz, []byte("CST-8"), 0600); err != nil {
		t.Fatal(err)
	}
	mockBus := `{call:function(){return {"Asia/Shanghai":{tzstring:"CST-8"},"Asia/Tokyo":{tzstring:"JST-9"}};},error:function(){return null;}}`
	replace := strings.NewReplacer(
		"uci.cursor()", fmt.Sprintf("uci.cursor(%q,%q,%q)", root, root+"/delta", root+"/overlay"),
		`require("ubus").connect(null, 1)`, mockBus,
		"/etc/config/", root+"/", "/etc/TZ", tz, "/tmp/localtime", root+"/localtime",
	)
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path == cronService {
			return run(cmd)
		}
		if slices.Equal(cmd.Args, []string{"/etc/init.d/system", "reload"}) {
			data, err := os.ReadFile(config)
			if err != nil {
				return err
			}
			for _, rule := range []string{"CST-8", "GMT0", "JST-9"} {
				if bytes.Contains(data, []byte("timezone '"+rule+"'")) {
					return os.WriteFile(tz, []byte(rule), 0600)
				}
			}
			t.Fatal("missing timezone")
		}
		if cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 || cmd.Args[1] != "-e" || (cmd.Args[2] != zoneReadCode && cmd.Args[2] != zoneWriteCode) {
			t.Fatal("unexpected command", cmd.Path)
		}
		cmd.Path, cmd.Args[2], cmd.Stderr = bin, replace.Replace(cmd.Args[2]), os.Stderr
		for _, raw := range []string{"/etc/", "cursor()", `require("ubus")`} {
			if strings.Contains(cmd.Args[2], raw) {
				t.Fatal("unisolated script", raw)
			}
		}
		return cmd.Run()
	}
	return s, config, tz
}

func TestTimezoneUCICronRollback(t *testing.T) {
	s, _, tz := timezoneUCIClient(t)
	c := s.client
	next := zoneSetting{"UTC", "GMT0"}
	s.fail = func(action string) bool {
		if action != "restart" {
			return false
		}
		if v, err := os.ReadFile(tz); err != nil || string(v) != next.Rule {
			t.Fatalf("new zone: %s %v", v, err)
		}
		s.running = false
		return true
	}
	if err := c.SetTimezone(t.Context(), Revision(zoneSetting{"Asia/Shanghai", "CST-8"}), next.Name); !errors.Is(err, ErrCronStopped) {
		t.Fatal(err)
	}
	got, err := c.readZones(t.Context())
	if err != nil || got.Name != "Asia/Shanghai" || got.Rule != "CST-8" || !got.Active || got.Pending || !s.running || !s.enabled || !slices.Equal(s.changes, []string{"restart", "start"}) {
		t.Fatal(got, err, s.cronState, s.changes)
	}
}

func TestTimezoneUCIStaleSave(t *testing.T) {
	s, config, _ := timezoneUCIClient(t)
	ctx, c := t.Context(), s.client
	read := func(want string) string {
		t.Helper()
		zones, err := c.Timezones(ctx)
		if err != nil || zones.Current != want || !ValidRevision(zones.Revision) {
			t.Fatalf("want %s, got %+v, err=%v", want, zones, err)
		}
		return zones.Revision
	}
	save := func(revision, zone string, want error, restarts int) {
		t.Helper()
		if err := c.SetTimezone(ctx, revision, zone); !errors.Is(err, want) || len(s.changes) != restarts {
			t.Fatalf("save %s: %v, cron=%v", zone, err, s.changes)
		}
	}
	original := read("Asia/Shanghai")
	save(original, "UTC", nil, 1)
	save(original, "UTC", nil, 1)
	save(original, "Asia/Tokyo", ErrTimezoneChanged, 1)
	save(read("UTC"), "Asia/Tokyo", nil, 2)

	// 在外部只调整同名地区的 POSIX 规则, 过期页面也必须保留该修改.
	current := read("Asia/Tokyo")
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	custom := bytes.ReplaceAll(data, []byte("JST-9"), []byte("JST-10"))
	if err := os.WriteFile(config, custom, 0600); err != nil {
		t.Fatal(err)
	}
	save(current, "UTC", ErrTimezoneChanged, 2)
	if got, err := os.ReadFile(config); err != nil || !bytes.Equal(got, custom) || read("Asia/Tokyo") == current {
		t.Fatal("external change", err)
	}
}
