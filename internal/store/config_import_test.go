package store

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
)

func checkConfigImport(t *testing.T, db *Store, want *ConfigImport) {
	t.Helper()
	var mask int
	if want != nil {
		mask = want.Pending
	}
	if got, err := db.PendingConfigImportSteps(t.Context()); err != nil || got != mask {
		t.Fatalf("pending steps: %d, %v, want %d", got, err, mask)
	}
	if got, err := db.PendingConfigImport(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("pending import: %+v, %v, want %+v", got, err, want)
	}
	var sync int
	if err := db.db.QueryRow("PRAGMA synchronous").Scan(&sync); err != nil || sync != 2 {
		t.Fatalf("synchronous after import: %d, %v", sync, err)
	}
}

func TestConfigImportMigrationAndRetry(t *testing.T) {
	legacy := RebootPlan{true, "01:25", []int{3, 7}}
	path := version4Database(t, legacy)
	t.Run("version8", func(t *testing.T) {
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		if _, err := raw.Exec(migrateCronSchema + portSchema + trafficResetSchema + trafficArchiveSchema); err != nil {
			t.Fatal(err)
		}
		checkMigrationVersion(t, raw, 8)
	})
	record := &ConfigImport{Before: []byte(`{"name":"old"}`), Target: []byte(`{"name":"new"}`)}
	t.Run("begin", func(t *testing.T) {
		db := openStore(t, path)
		checkMigrationVersion(t, db.db, 9)
		checkConfigImport(t, db, nil)
		if err := db.BeginConfigImport(t.Context(), record.Before, record.Target); err != nil {
			t.Fatal(err)
		}
		checkConfigImport(t, db, record)
		// 逐项写入后, 模拟仅恢复部分配置, 重启时只剩第 0 和第 2 位.
		for _, pending := range []int{0b0001, 0b0011, 0b0111, 0b1111, 0b0111, 0b0101} {
			if err := db.SetConfigImportPending(t.Context(), pending); err != nil {
				t.Fatal(err)
			}
			record.Pending = pending
			checkConfigImport(t, db, record)
		}
	})

	// 重新打开后, 存在恢复记录时其他连接发起的导入要保留原数据.
	ctx := t.Context()
	db := openStore(t, path)
	checkConfigImport(t, db, record)
	before := snapshot(t, db)
	if len(before.DeviceNotes) != 1 || before.DeviceNotes[0].Note != "家用" {
		t.Fatalf("migrated notes: %+v", before.DeviceNotes)
	}
	cfg := Config{90, 4, 9090, DefaultRebootPlan(), []DeviceNote{{"02:11:22:33:44:01", "书房"}}}
	other := openStore(t, path)
	if other.BeginConfigImport(ctx, record.Target, record.Before) == nil || other.ImportConfig(ctx, cfg) == nil {
		t.Fatal("concurrent import accepted")
	}
	// 在清理旧计划和恢复记录后触发写入错误, 验证二者和应用设置一起回滚.
	if _, err := db.db.Exec(`CREATE TRIGGER reject_note BEFORE INSERT ON device_notes
		BEGIN SELECT RAISE(ABORT,'reject'); END`); err != nil {
		t.Fatal(err)
	}
	if db.FinishConfigImport(ctx, &cfg) == nil {
		t.Fatal("expected database failure")
	}
	checkConfigImport(t, db, record)
	if got := snapshot(t, db); !reflect.DeepEqual(got, before) {
		t.Fatalf("partial import: %+v", got)
	}
	if got, err := db.LegacyRebootPlan(ctx); err != nil || !reflect.DeepEqual(got, &legacy) {
		t.Fatalf("legacy plan after failure: %+v, %v", got, err)
	}
	if _, err := db.db.Exec("DROP TRIGGER reject_note"); err != nil {
		t.Fatal(err)
	}
	if err := other.FinishConfigImport(ctx, &cfg); err != nil {
		t.Fatal(err)
	}
	checkConfigImport(t, db, nil)
	if got := snapshot(t, db); !reflect.DeepEqual(got, cfg) {
		t.Fatalf("config after retry: %+v", got)
	}
	if got, err := db.LegacyRebootPlan(ctx); err != nil || got != nil {
		t.Fatalf("legacy plan after retry: %+v, %v", got, err)
	}
}

func TestConfigImportValidationAndClear(t *testing.T) {
	ctx := t.Context()
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	cfg := snapshot(t, db)
	if db.SetConfigImportPending(ctx, 1) == nil || db.FinishConfigImport(ctx, &cfg) == nil || db.FinishConfigImport(ctx, nil) == nil {
		t.Fatal("missing record accepted")
	}
	data := []byte("{}")
	large := append(bytes.Repeat([]byte(" "), maxConfigSnapshot-1), data...)
	for _, invalid := range [][]byte{nil, []byte("{"), []byte{'"', 255, '"'}, large} {
		if db.BeginConfigImport(ctx, invalid, data) == nil || db.BeginConfigImport(ctx, data, invalid) == nil {
			t.Fatalf("accepted invalid snapshot of size %d", len(invalid))
		}
	}
	if err := db.BeginConfigImport(ctx, data, data); err != nil {
		t.Fatal(err)
	}
	if db.SetConfigImportPending(ctx, -1) == nil || db.SetConfigImportPending(ctx, 16) == nil || db.FinishConfigImport(ctx, &Config{}) == nil {
		t.Fatal("invalid pending mask or settings accepted")
	}
	for _, mask := range []int{0b1010, 0b1000, 0} {
		if err := db.SetConfigImportPending(ctx, mask); err != nil {
			t.Fatal(err)
		}
	}
	checkConfigImport(t, db, &ConfigImport{Before: data, Target: data})
	if err := db.FinishConfigImport(ctx, nil); err != nil {
		t.Fatal(err)
	}
	checkConfigImport(t, db, nil)
	if got := snapshot(t, db); !reflect.DeepEqual(got, cfg) {
		t.Fatalf("config after rollback: %+v", got)
	}
}

func TestConfigImportCorruption(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		stepsIntact bool
	}{
		{"changed mask", "UPDATE config_import_step SET pending=1", false},
		{"changed JSON", `UPDATE config_import SET target_json=CAST('{"name":"oops"}' AS BLOB)`, true},
		{"invalid mask", "PRAGMA ignore_check_constraints=1; UPDATE config_import_step SET pending=256", false},
		{"short digest", "PRAGMA ignore_check_constraints=1; UPDATE config_import SET digest=zeroblob(31)", false},
		{"long progress digest", "PRAGMA ignore_check_constraints=1; UPDATE config_import_step SET pending_digest=zeroblob(33)", false},
		{"lost mask", "DELETE FROM config_import_step", false},
		{"lost snapshots", "DELETE FROM config_import", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
			if err := db.BeginConfigImport(ctx, []byte("{}"), []byte("{}")); err != nil {
				t.Fatal(err)
			}
			if _, err := db.db.Exec(tc.query); err != nil {
				t.Fatal(err)
			}
			// 进度查询只核对摘要和恢复位, JSON 损坏由完整读取拦截.
			if got, err := db.PendingConfigImportSteps(ctx); got != 0 || (err == nil) != tc.stepsIntact {
				t.Fatalf("pending steps: %d, %v, steps intact=%t", got, err, tc.stepsIntact)
			}
			if got, err := db.PendingConfigImport(ctx); err == nil || got != nil {
				t.Fatalf("corrupt pending record: %+v, %v", got, err)
			}
			if db.ImportConfig(ctx, snapshot(t, db)) == nil {
				t.Fatal("import accepted over a damaged record")
			}
		})
	}
}
