package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestTrafficArchiveLookup(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data", "traffic.db")
	reader, writer := openStore(t, path), openStore(t, path)
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	day := start.Format(time.DateOnly)
	check := func(want string, count int) {
		t.Helper()
		if got, err := reader.TrafficArchiveFingerprint(ctx, day); err != nil || got != want {
			t.Fatalf("fingerprint: %q, %v", got, err)
		}
		if got, err := reader.TrafficArchiveCount(ctx); err != nil || got != count {
			t.Fatalf("count: %d, %v", got, err)
		}
	}
	check("", 0)
	// 累计写入失败时, 另一个进程看到的指纹和计数都应保持原样.
	if err := writer.ArchiveTrafficDay(ctx, day, "first", start, map[string]TrafficCounts{"bad": {Upload: 1}}); err == nil {
		t.Fatal("accepted invalid MAC")
	}
	check("", 0)
	for range 2 {
		if err := writer.ArchiveTrafficDay(ctx, day, "first", start, nil); err != nil {
			t.Fatal(err)
		}
		check("first", 1)
	}
	next := start.AddDate(0, 0, 1)
	if err := writer.ArchiveTrafficDay(ctx, next.Format(time.DateOnly), "second", next, nil); err != nil {
		t.Fatal(err)
	}
	check("first", 2)
	if _, err := reader.TrafficArchiveFingerprint(ctx, "2026-09-31"); !errors.Is(err, errTrafficArchive) {
		t.Fatal("invalid day", err)
	}
	// 损坏的空指纹应阻止清理, 也应阻止把同一天再次计入累计.
	if _, err := writer.db.Exec("PRAGMA ignore_check_constraints=1; UPDATE traffic_archive_days SET fingerprint=''"); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.TrafficArchiveFingerprint(ctx, day); !errors.Is(err, errTrafficArchive) {
		t.Fatal("empty fingerprint", err)
	}
	if err := writer.ArchiveTrafficDay(ctx, day, "first", start, nil); !errors.Is(err, errTrafficArchive) {
		t.Fatal("damaged archive", err)
	}
}

func BenchmarkTrafficArchiveLookup(b *testing.B) {
	db, err := Open(filepath.Join(b.TempDir(), "data", "traffic.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	day := start.Format(time.DateOnly)
	rows := make(map[string]TrafficCounts, 1000)
	for i := range 1000 {
		rows[fmt.Sprintf("02:00:00:00:%02x:%02x", i>>8, i&255)] = TrafficCounts{Upload: 1}
	}
	if err := db.ArchiveTrafficDay(b.Context(), day, "file", start, rows); err != nil {
		b.Fatal(err)
	}
	b.Run("full", func(b *testing.B) {
		for b.Loop() {
			if _, err := db.TrafficArchive(b.Context()); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("fingerprint", func(b *testing.B) {
		for b.Loop() {
			if _, err := db.TrafficArchiveFingerprint(b.Context(), day); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("count", func(b *testing.B) {
		for b.Loop() {
			if _, err := db.TrafficArchiveCount(b.Context()); err != nil {
				b.Fatal(err)
			}
		}
	})
}
