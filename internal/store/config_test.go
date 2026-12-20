package store

import (
	"encoding/json"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func snapshot(t *testing.T, db *Store) Config {
	t.Helper()
	cfg, err := db.ExportConfig(t.Context())
	if err != nil || !cfg.Valid() {
		t.Fatalf("export: %+v, %v", cfg, err)
	}
	return cfg
}

func TestConfigMigration(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "data")
	source := openStore(t, filepath.Join(dir, "source.db"))
	target := openStore(t, filepath.Join(dir, "target.db"))
	now := time.Date(2026, 1, 5, 0, 29, 10, 0, time.FixedZone("CST", 8*3600))
	source.now = func() time.Time { return now }
	target.now = source.now
	version := [32]byte{1}
	login := func(db *Store) string {
		t.Helper()
		token, _, err := db.Create(ctx, "", version)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	foreign, active, other := login(source), login(target), login(target)
	if err := source.SetSettings(ctx, Settings{SessionTTL: 90 * time.Second, MaxSessions: 1}); err != nil {
		t.Fatal(err)
	}
	if err := source.SetPort(ctx, 9000); err != nil {
		t.Fatal(err)
	}
	for _, row := range []DeviceNote{{"02:11:22:33:44:02", "离线🙂"}, {"02:11:22:33:44:01", "手机"}} {
		if err := source.SetDeviceNote(ctx, row.MAC, "", row.Note); err != nil {
			t.Fatal(err)
		}
	}
	if err := target.SetDeviceNote(ctx, "02:11:22:33:44:03", "", "原备注"); err != nil {
		t.Fatal(err)
	}
	if err := source.RecordShutdown(ctx, "source", now.Add(-time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if err := target.RecordShutdown(ctx, "target", now.Add(-2*time.Hour), now); err != nil {
		t.Fatal(err)
	}
	// 两台路由器拥有同一个 MAC 的不同统计基准, JSON 迁移后各自沿用本机值.
	const mac = "02:11:22:33:44:01"
	if err := source.SetTrafficReset(ctx, mac, TrafficReset{At: now.Unix(), Day: now.Format(time.DateOnly), Upload: 10}); err != nil {
		t.Fatal(err)
	}
	local := TrafficReset{At: now.Unix() - 3600, Day: now.Add(-time.Hour).Format(time.DateOnly), Download: 100}
	if err := target.SetTrafficReset(ctx, mac, local); err != nil {
		t.Fatal(err)
	}
	cfg := snapshot(t, source)
	// 模拟导出接口从 cron 读取计划并填入兼容的备份格式.
	cfg.RebootPlan = RebootPlan{true, "00:30", []int{1, 2}}
	want := `{"sessionTTLSeconds":90,"maxSessions":1,"port":9000,"rebootPlan":{"enabled":true,"time":"00:30","days":[1,2]},"deviceNotes":[{"mac":"02:11:22:33:44:01","note":"手机"},{"mac":"02:11:22:33:44:02","note":"离线🙂"}]}`
	if data, err := json.Marshal(cfg); err != nil || string(data) != want {
		t.Fatalf("backup: %s, %v", data, err)
	}
	if err := target.ImportConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	cfg.RebootPlan = DefaultRebootPlan()
	if got := snapshot(t, target); !reflect.DeepEqual(got, cfg) {
		t.Fatalf("restored: %+v", got)
	}
	checkSession(t, target, active, version, true)
	checkSession(t, target, other, version, true)
	checkSession(t, target, foreign, version, false)
	if got, err := target.TrafficReset(ctx, mac); err != nil || got != local {
		t.Fatalf("local traffic reset changed: %+v, %v", got, err)
	}
	if history, err := target.PowerHistory(ctx, ""); err != nil || len(history) != 1 || !history[0].Started.Equal(now.Add(-2*time.Hour)) {
		t.Fatalf("history: %+v, %v", history, err)
	}
	if got, err := target.LegacyRebootPlan(ctx); err != nil || got != nil {
		t.Fatalf("unexpected pending plan: %+v, %v", got, err)
	}
}

func TestConfigValidation(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	before := snapshot(t, db)
	if before.DeviceNotes == nil || len(before.DeviceNotes) != 0 {
		t.Fatalf("default notes: %#v", before.DeviceNotes)
	}
	for _, edit := range []func(*Config){
		func(c *Config) { c.SessionTTLSeconds = 59 },
		func(c *Config) { c.SessionTTLSeconds = 259201 },
		func(c *Config) { c.SessionTTLSeconds = math.MaxInt64 },
		func(c *Config) { c.MaxSessions = 0 },
		func(c *Config) { c.MaxSessions = 1025 },
		func(c *Config) { c.Port = 22 },
		func(c *Config) { c.Port = 65536 },
		func(c *Config) { c.RebootPlan.Time = "24:00" },
		func(c *Config) { c.RebootPlan.Days = []int{1, 1} },
		func(c *Config) { c.DeviceNotes = nil },
		func(c *Config) { c.DeviceNotes = append(c.DeviceNotes, c.DeviceNotes[0]) },
		func(c *Config) { c.DeviceNotes[0].MAC = "short" },
		func(c *Config) { c.DeviceNotes[0].MAC = "02:11:22:33:44:AA" },
		func(c *Config) { c.DeviceNotes[0].Note = "" },
		func(c *Config) { c.DeviceNotes[0].Note = "abc\x00d" },
		func(c *Config) { c.DeviceNotes[0].Note = strings.Repeat("汉", 65) },
	} {
		cfg := before
		cfg.DeviceNotes = []DeviceNote{{"02:11:22:33:44:aa", "ok"}}
		edit(&cfg)
		if cfg.Valid() || db.ImportConfig(t.Context(), cfg) == nil {
			t.Fatalf("accepted %+v", cfg)
		}
	}
	if got := snapshot(t, db); !reflect.DeepEqual(got, before) {
		t.Fatalf("config changed: %+v", got)
	}
}

func TestConfigImportRollback(t *testing.T) {
	ctx := t.Context()
	pending := RebootPlan{true, "01:25", []int{3, 7}}
	db := openStore(t, version4Database(t, pending))
	if err := db.SetDeviceNote(ctx, "02:11:22:33:44:01", "", "原值"); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, db)
	// 在第二条备注写入时触发数据库错误, 验证先前所有改动一起回滚.
	_, err := db.db.ExecContext(ctx, `CREATE TRIGGER reject_second BEFORE INSERT ON device_notes
		WHEN NEW.note='reject' BEGIN SELECT RAISE(ABORT,'reject'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		SessionTTLSeconds: 60, MaxSessions: 1024, Port: 9090,
		RebootPlan:  RebootPlan{true, "09:00", []int{5}},
		DeviceNotes: []DeviceNote{{"02:11:22:33:44:02", strings.Repeat("汉", 64)}, {"02:11:22:33:44:03", "reject"}},
	}
	if !cfg.Valid() || db.ImportConfig(ctx, cfg) == nil {
		t.Fatal("expected database failure")
	}
	if got := snapshot(t, db); !reflect.DeepEqual(got, before) {
		t.Fatalf("partial migration: %+v", got)
	}
	if got, err := db.LegacyRebootPlan(ctx); err != nil || !reflect.DeepEqual(got, &pending) {
		t.Fatalf("pending plan changed on failed import: %+v, %v", got, err)
	}
	cfg.DeviceNotes = []DeviceNote{}
	if err := db.ImportConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got, err := db.LegacyRebootPlan(ctx); err != nil || got != nil {
		t.Fatalf("pending plan after successful import: %+v, %v", got, err)
	}
	cfg.RebootPlan = DefaultRebootPlan()
	if got := snapshot(t, db); !reflect.DeepEqual(got, cfg) {
		t.Fatalf("clear notes: %+v", got)
	}
}

func TestConfigConsistentSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	reader, writer := openStore(t, path), openStore(t, path)
	a := snapshot(t, reader)
	b := Config{60, 1, 9090, DefaultRebootPlan(), []DeviceNote{{"02:11:22:33:44:55", "家用"}}}
	ctx := t.Context()
	finished := make(chan error, 1)
	// 另一连接交替替换整套设置, 每份导出都应对应一次完整提交.
	go func() {
		for i := range 10 {
			if err := writer.ImportConfig(ctx, []Config{b, a}[i%2]); err != nil {
				finished <- err
				return
			}
		}
		finished <- nil
	}()
	for range 10 {
		got, err := reader.ExportConfig(ctx)
		if err != nil || (!reflect.DeepEqual(got, a) && !reflect.DeepEqual(got, b)) {
			t.Errorf("snapshot: %+v, %v", got, err)
		}
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}
