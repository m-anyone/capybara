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
	if err := source.SetRebootPlan(ctx, RebootPlan{true, "00:30", []int{2, 1}}); err != nil {
		t.Fatal(err)
	}
	if claimed, err := source.ClaimReboot(ctx, now.Add(time.Minute)); err != nil || !claimed {
		t.Fatalf("source claim: %t, %v", claimed, err)
	}
	for _, row := range []DeviceNote{{"02:11:22:33:44:02", "离线🙂"}, {"02:11:22:33:44:01", "手机"}} {
		if err := source.SetDeviceNote(ctx, row.MAC, row.Note); err != nil {
			t.Fatal(err)
		}
	}
	if err := target.SetDeviceNote(ctx, "02:11:22:33:44:03", "原备注"); err != nil {
		t.Fatal(err)
	}
	if err := source.RecordShutdown(ctx, "source", now.Add(-time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if err := target.RecordShutdown(ctx, "target", now.Add(-2*time.Hour), now); err != nil {
		t.Fatal(err)
	}
	cfg := snapshot(t, source)
	want := `{"sessionTTLSeconds":90,"maxSessions":1,"rebootPlan":{"enabled":true,"time":"00:30","days":[1,2]},"deviceNotes":[{"mac":"02:11:22:33:44:01","note":"手机"},{"mac":"02:11:22:33:44:02","note":"离线🙂"}]}`
	if data, err := json.Marshal(cfg); err != nil || string(data) != want {
		t.Fatalf("backup: %s, %v", data, err)
	}
	if err := target.ImportConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, target); !reflect.DeepEqual(got, cfg) {
		t.Fatalf("restored: %+v", got)
	}
	checkSession(t, target, active, version, true)
	checkSession(t, target, other, version, true)
	checkSession(t, target, foreign, version, false)
	if history, err := target.PowerHistory(ctx, ""); err != nil || len(history) != 1 || !history[0].Started.Equal(now.Add(-2*time.Hour)) {
		t.Fatalf("history: %+v, %v", history, err)
	}
	// 源设备已认领的重启时间仍可在目标设备正常执行.
	if claimed, err := target.ClaimReboot(ctx, now.Add(time.Minute)); err != nil || !claimed {
		t.Fatalf("target claim: %t, %v", claimed, err)
	}
}

func TestConfigPlanTiming(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	ctx := t.Context()
	now := time.Date(2026, 1, 5, 0, 30, 10, 0, time.FixedZone("CST", 8*3600))
	db.now = func() time.Time { return now.UTC() }
	cfg := snapshot(t, db)
	cfg.RebootPlan = RebootPlan{true, "00:30", []int{2, 1}}
	check := func(want bool) {
		t.Helper()
		if err := db.ImportConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		if claimed, err := db.ClaimReboot(ctx, now); err != nil || claimed != want {
			t.Fatalf("claim %t, %v, want %t", claimed, err, want)
		}
	}
	check(false)
	now = now.AddDate(0, 0, 1)
	// 仅调整星期排序和会话设置时保留原计划生效时间.
	cfg.RebootPlan.Days = []int{1, 2}
	cfg.MaxSessions++
	check(true)
	// 修改计划后模拟时区回拨, 当地同一分钟的任务仍只执行一次.
	cfg.RebootPlan.Days = []int{2}
	now = now.Add(time.Hour).In(time.FixedZone("UTC+7", 7*3600))
	db.now = func() time.Time { return now.Add(-time.Minute) }
	check(false)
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
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	if err := db.SetDeviceNote(ctx, "02:11:22:33:44:01", "原值"); err != nil {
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
		SessionTTLSeconds: 60, MaxSessions: 1024,
		RebootPlan:  RebootPlan{true, "09:00", []int{5}},
		DeviceNotes: []DeviceNote{{"02:11:22:33:44:02", strings.Repeat("汉", 64)}, {"02:11:22:33:44:03", "reject"}},
	}
	if !cfg.Valid() || db.ImportConfig(ctx, cfg) == nil {
		t.Fatal("expected database failure")
	}
	if got := snapshot(t, db); !reflect.DeepEqual(got, before) {
		t.Fatalf("partial migration: %+v", got)
	}
	cfg.DeviceNotes = []DeviceNote{}
	if err := db.ImportConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, db); !reflect.DeepEqual(got, cfg) {
		t.Fatalf("clear notes: %+v", got)
	}
}

func TestConfigConsistentSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	reader, writer := openStore(t, path), openStore(t, path)
	a := snapshot(t, reader)
	b := Config{60, 1, RebootPlan{true, "22:00", []int{7}}, []DeviceNote{{"02:11:22:33:44:55", "家用"}}}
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
