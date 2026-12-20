package store

import (
	"database/sql"
	"maps"
	"math"
	"path/filepath"
	"testing"
)

func TestTrafficResetMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	const mac = "02:ab:cd:ef:12:34"
	const other = "aa:bb:cc:dd:ee:ff"
	if err := prepareFile(path); err != nil {
		t.Fatal(err)
	}
	t.Run("version6", func(t *testing.T) {
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		if _, err := raw.Exec(schema + rebootSchema + powerSchema + deviceNotesSchema + migrateCronSchema + portSchema); err != nil {
			t.Fatal(err)
		}
		old := &Store{db: raw}
		if err := old.SetDeviceNote(t.Context(), mac, "", "手机"); err != nil {
			t.Fatal(err)
		}
		if err := old.SetPort(t.Context(), 9000); err != nil {
			t.Fatal(err)
		}
	})

	first := TrafficReset{At: 1760000000, Pending: true}
	next := TrafficReset{At: 1760000100, Day: "2025-10-09", Upload: math.MaxUint64, Download: 1 << 63}
	t.Run("upgrade", func(t *testing.T) {
		ctx := t.Context()
		db := openStore(t, path)
		checkMigrationVersion(t, db.db, 9)
		if cfg := snapshot(t, db); cfg.Port != 9000 || len(cfg.DeviceNotes) != 1 || cfg.DeviceNotes[0] != (DeviceNote{mac, "手机"}) {
			t.Fatalf("existing configuration changed: %+v", cfg)
		}
		if got, err := db.TrafficReset(ctx, mac); err != nil || got != (TrafficReset{}) {
			t.Fatalf("missing reset: %+v, %v", got, err)
		}
		if got, err := db.TrafficResets(ctx); err != nil || len(got) != 0 {
			t.Fatalf("initial resets: %+v, %v", got, err)
		}
		for _, key := range []string{mac, other} {
			if err := db.SetTrafficReset(ctx, key, first); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.SetTrafficReset(ctx, mac, next); err != nil {
			t.Fatal(err)
		}
	})

	db := openStore(t, path)
	want := map[string]TrafficReset{mac: next, other: first}
	for key, reset := range want {
		if got, err := db.TrafficReset(t.Context(), key); err != nil || got != reset {
			t.Fatalf("reset %s: %+v, %v", key, got, err)
		}
	}
	if got, err := db.TrafficResets(t.Context()); err != nil || !maps.Equal(got, want) {
		t.Fatalf("resets: %+v, %v", got, err)
	}
}

func TestTrafficResetCompareAndSwap(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db, other := openStore(t, path), openStore(t, path)
	const mac = "02:ab:cd:ef:12:34"
	pending := TrafficReset{At: 1760000000, Pending: true}
	sample := TrafficReset{At: pending.At, Day: "2025-10-09", Upload: math.MaxUint64, Download: 1 << 63}
	if err := db.SetTrafficReset(ctx, mac, pending); err != nil {
		t.Fatal(err)
	}
	// 两个连接同时取得首个有效采样时, 只接纳先完成写入的值.
	type outcome struct {
		ok  bool
		err error
	}
	results := make(chan outcome, 2)
	for _, writer := range []*Store{db, other} {
		go func() {
			ok, err := writer.CompareAndSwapTrafficReset(ctx, mac, pending, sample)
			results <- outcome{ok, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.ok == b.ok {
		t.Fatalf("concurrent update: %+v, %+v", a, b)
	}
	for _, stale := range []TrafficReset{
		{At: sample.At + 1, Day: sample.Day, Upload: sample.Upload, Download: sample.Download},
		{At: sample.At, Day: "2025-10-08", Upload: sample.Upload, Download: sample.Download},
		{At: sample.At, Day: sample.Day, Upload: 1, Download: sample.Download},
		{At: sample.At, Day: sample.Day, Upload: sample.Upload, Download: 1},
		{At: sample.At, Day: sample.Day, Upload: sample.Upload, Download: sample.Download, Pending: true},
	} {
		if ok, err := db.CompareAndSwapTrafficReset(ctx, mac, stale, pending); ok || err != nil {
			t.Fatalf("stale update %+v: %v, %v", stale, ok, err)
		}
	}
	if ok, err := db.CompareAndSwapTrafficReset(ctx, "02:ab:cd:ef:12:35", sample, pending); ok || err != nil {
		t.Fatalf("other device: %v, %v", ok, err)
	}
	if got, err := db.TrafficReset(ctx, mac); err != nil || got != sample {
		t.Fatalf("counter changed: %+v, %v", got, err)
	}
	if ok, err := db.CompareAndSwapTrafficReset(ctx, mac, sample, pending); !ok || err != nil {
		t.Fatalf("new pending reset: %v, %v", ok, err)
	}
}

func TestTrafficResetValidation(t *testing.T) {
	ctx := t.Context()
	db := openStore(t, filepath.Join(t.TempDir(), "data", "capybara.db"))
	const mac = "00:ab:cd:ef:12:34"
	first := TrafficReset{At: 1}
	if err := db.SetTrafficReset(ctx, mac, first); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		"", "00:ab:cd:ef:12", "00:AB:cd:ef:12:34", "00-ab-cd-ef-12-34", "00:ab:cd:ef:12:34:56:78",
		"01:ab:cd:ef:12:34", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "00:ab:cd:ef:zz:34",
	} {
		if err := db.SetTrafficReset(ctx, invalid, first); err == nil {
			t.Errorf("accepted invalid MAC %q", invalid)
		}
		if _, err := db.TrafficReset(ctx, invalid); err == nil {
			t.Errorf("looked up invalid MAC %q", invalid)
		}
	}
	for _, at := range []int64{0, -1} {
		if err := db.SetTrafficReset(ctx, mac, TrafficReset{At: at}); err == nil {
			t.Errorf("accepted invalid time %d", at)
		}
	}
	for _, day := range []string{"2025-10-9", "2025-02-29", "2025-10-09T00:00:00Z"} {
		invalid := TrafficReset{At: first.At, Day: day}
		if err := db.SetTrafficReset(ctx, mac, invalid); err == nil {
			t.Errorf("accepted invalid day %q", day)
		}
		if _, err := db.CompareAndSwapTrafficReset(ctx, mac, first, invalid); err == nil {
			t.Errorf("accepted invalid replacement day %q", day)
		}
		if _, err := db.CompareAndSwapTrafficReset(ctx, mac, invalid, first); err == nil {
			t.Errorf("accepted invalid previous day %q", day)
		}
	}
	if rows, err := db.TrafficResets(ctx); err != nil || len(rows) != 1 || rows[mac] != first {
		t.Fatalf("unexpected changes: %+v, %v", rows, err)
	}
	if _, err := db.db.Exec("UPDATE traffic_resets SET reset_day='2025-02-29'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.TrafficReset(ctx, mac); err == nil {
		t.Fatal("accepted corrupt reset day")
	}
}
