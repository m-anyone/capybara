package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func TestImportSnapshotFormat(t *testing.T) {
	cfg, err := parseBackup([]byte(backupV1))
	if err != nil {
		t.Fatal(err)
	}
	cfg.App.Port = 9090
	data, err := cfg.system().snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := decodeImportSnapshot(data); err != nil || !reflect.DeepEqual(got, cfg.system()) {
		t.Fatalf("snapshot: %+v, %v", got, err)
	}
	if _, err := parseBackup(data); err == nil || bytes.Contains(data, []byte(`"app"`)) {
		t.Fatal("expected a private system snapshot")
	}
	for _, change := range [][2]string{
		{importSnapshotFormat, "unknown"}, {"Office-Router", "-bad"}, {"Asia/Shanghai", "../UTC"},
		{"office.lan", "*"}, {`"hosts"`, `"hosts":[],"hosts"`}, {`"rebootPlan"`, `"rebootPlan2"`},
		{`"enabled":false`, `"enabled":null`}, {"04:00", "24:00"}, {"[1,7]", "[1,1]"},
		{`"hostname"`, `"deviceNotes":[],"hostname"`},
		{`"hostname"`, `"configuredHostname":null,"hostname"`},
		{`"hostname"`, `"configuredHostname":"a\nb","hostname"`},
	} {
		invalid := strings.Replace(string(data), change[0], change[1], 1)
		if _, err := decodeImportSnapshot([]byte(invalid)); err == nil {
			t.Errorf("accepted change %q -> %q", change[0], change[1])
		}
	}
	// 旧版快照即使只有应用字段损坏也应保留现场.
	legacy := strings.Replace(backupV1, `"maxSessions":64`, `"maxSessions":0`, 1)
	if _, err := decodeImportSnapshot([]byte(legacy)); err == nil {
		t.Fatal("accepted malformed legacy snapshot")
	}
}

func TestImportOriginalHostnameSnapshot(t *testing.T) {
	cfg, err := parseBackup([]byte(backupV1))
	if err != nil {
		t.Fatal(err)
	}
	for _, names := range []openwrt.HostnameState{
		{Hostname: "old.router", Configured: ""},
		{Hostname: "old.router", Configured: "old.router"},
		{Hostname: "Office-Router", Configured: "Saved"},
	} {
		cfg.Hostname = names.ConfiguredName()
		current := configSnapshot{backupConfig: cfg, names: names}
		data, err := current.system().snapshot()
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeImportSnapshot(data)
		if err != nil || got.hostnameState() != names {
			t.Fatalf("restored %+v, want %+v, err=%v", got.hostnameState(), names, err)
		}
	}
	// 两处原值只供服务端恢复. 上传文件仅接受一个设备名.
	extra := strings.Replace(backupV1, `"hostname"`, `"configuredHostname":"Saved","hostname"`, 1)
	if _, err := parseBackup([]byte(extra)); err == nil {
		t.Fatal("accepted private hostname in a public backup")
	}
}

func TestImportSnapshotStorage(t *testing.T) {
	for _, count := range []int{100, 1000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "data", "capybara.db")
			db := openDatabase(t, path)
			r := &fakeRouter{zone: "UTC", hostname: "test-router", plan: store.DefaultRebootPlan()}
			h := New(r, fstest.MapFS{}, db)
			c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
			ctx := t.Context()
			app, err := db.ExportConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for i := range count {
				app.DeviceNotes = append(app.DeviceNotes, store.DeviceNote{
					MAC: fmt.Sprintf("02:00:00:00:%02x:%02x", i>>8, i&255), Note: fmt.Sprintf("测试设备-%04d", i),
				})
			}
			if err := db.ImportConfig(ctx, app); err != nil {
				t.Fatal(err)
			}

			// 保留全部设备备注, 从导出的备份中仅修改主机名. 恢复记录应能放进现有表页.
			w := configRequest(h, c, "GET", "", nil)
			cfg, err := parseBackup(w.Body.Bytes())
			if w.Code != 200 || err != nil || !reflect.DeepEqual(cfg.App, app) {
				t.Fatalf("export: %d, %v", w.Code, err)
			}
			cfg.Hostname = "test-host-0"
			body, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			w = configRequest(h, c, "PUT", string(body), nil)
			if w.Code != 204 || r.hostname != cfg.Hostname || r.writes != 1 {
				t.Fatalf("import: %d, name=%s, writes=%d", w.Code, r.hostname, r.writes)
			}
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("backup=%d bytes, SQLite before=%d after=%d", len(body), before.Size(), after.Size())
			if after.Size() > before.Size() {
				t.Error("system-only import grew the database")
			}
			if got, err := db.ExportConfig(ctx); err != nil || !reflect.DeepEqual(got, app) {
				t.Fatalf("application settings changed: %v", err)
			}
		})
	}
}
