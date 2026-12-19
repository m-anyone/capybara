package openwrt

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNLBWRetentionDirectory(t *testing.T) {
	for payload, want := range map[string]string{
		`{"dir":"/etc/nlbwmon-data","interval":"2020-01-01/1"}`:        "/etc/nlbwmon-data",
		`{"dir":"/etc/nlbwmon-daily","interval":"2020-01-01/1"}`:       "/etc/nlbwmon-daily",
		`{"dir":"/etc/nlbwmon-data","interval":"1"}`:                   "",
		`{"dir":"/etc/other","interval":"2020-01-01/1"}`:               "",
		`{"dir":"/etc/../etc/nlbwmon-data","interval":"2020-01-01/1"}`: "",
		`{}`: "",
	} {
		c := nlbwClient(t, payload, "/usr/bin/ucode", "-e", nlbwRetentionCode)
		if got, err := c.retentionDir(t.Context()); got != want || (err == nil) != (want != "") {
			t.Fatalf("config %s: %q, %v", payload, got, err)
		}
	}
	if err := new(Client).RemoveTrafficDay(t.Context(), "2024-02-29", ""); err == nil {
		t.Fatal("accepted empty fingerprint")
	}
}

func dailyFixture(t *testing.T, count uint32, compressed bool) []byte {
	t.Helper()
	raw := make([]byte, 40+72*count)
	copy(raw, "nlbm")
	binary.BigEndian.PutUint32(raw[4:], count)
	binary.BigEndian.PutUint32(raw[8:], 20240229)
	raw[16] = 2
	binary.BigEndian.PutUint32(raw[32:], 1)
	if !compressed {
		return raw
	}
	return gzipDailyFile(t, raw)
}

func gzipDailyFile(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeDailyFile(t *testing.T, name string, data []byte) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "nlbwmon-data")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func TestNLBWRetentionFingerprintAndCleanup(t *testing.T) {
	const day = "2024-02-29"
	for name, zipped := range map[string]bool{"20240229.db": false, "20240229.db.gz": true} {
		t.Run(name, func(t *testing.T) {
			dir, path := writeDailyFile(t, name, dailyFixture(t, 0, zipped))
			before, err := inspectTrafficFile(t.Context(), dir, day, "", nil)
			if err != nil || len(before) != 64 {
				t.Fatalf("empty day: %q, %v", before, err)
			}
			if err := os.WriteFile(path, dailyFixture(t, 2, zipped), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := inspectTrafficFile(t.Context(), dir, day, before, nil); err == nil {
				t.Fatal("removed changed archive")
			}
			current, err := inspectTrafficFile(t.Context(), dir, day, "", nil)
			if err != nil || current == before {
				t.Fatalf("updated day: %q, %v", current, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := inspectTrafficFile(ctx, dir, day, current, nil); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel: %v", err)
			}
			if _, err := inspectTrafficFile(t.Context(), dir, day, current, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("completed file still present: %v", err)
			}
		})
	}
}

func TestNLBWRetentionKeepsUnsafeFiles(t *testing.T) {
	const day = "2024-02-29"
	for name, change := range map[string]func(string) error{
		"hard link": func(path string) error { return os.Link(path, path+".bak") },
		"symlink": func(path string) error {
			if err := os.Rename(path, path+".bak"); err != nil {
				return err
			}
			return os.Symlink(path+".bak", path)
		},
		"two formats":        func(path string) error { return os.WriteFile(path+".gz", dailyFixture(t, 1, true), 0600) },
		"writable file":      func(path string) error { return os.Chmod(path, 0666) },
		"writable directory": func(path string) error { return os.Chmod(filepath.Dir(path), 0777) },
	} {
		t.Run(name, func(t *testing.T) {
			dir, path := writeDailyFile(t, "20240229.db", dailyFixture(t, 1, false))
			fingerprint, err := inspectTrafficFile(t.Context(), dir, day, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := change(path); err != nil {
				t.Fatal(err)
			}
			if _, err := inspectTrafficFile(t.Context(), dir, day, fingerprint, nil); err == nil {
				t.Fatal("cleanup accepted unsafe file")
			}
			if _, err := os.Lstat(path); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNLBWRetentionRejectsDamagedData(t *testing.T) {
	raw := dailyFixture(t, 1, false)
	gzipBad := dailyFixture(t, 1, true)
	gzipBad[len(gzipBad)-8] ^= 1
	for name, data := range map[string][]byte{
		"20240229.db.gz": gzipBad,
		"20240229.db":    raw[:len(raw)-1],
		"20240228.db":    raw,
	} {
		dir, _ := writeDailyFile(t, name, data)
		day := "2024-02-" + name[6:8]
		if _, err := inspectTrafficFile(t.Context(), dir, day, "", nil); err == nil {
			t.Errorf("accepted invalid archive %s", name)
		}
	}
}

func TestNLBWRetentionVerifyRows(t *testing.T) {
	const day = "2024-02-29"
	const a, b = "02:00:00:00:00:01", "02:00:00:00:00:02"
	raw := dailyFixture(t, 5, false)
	put := func(index int, first, last byte, up, down uint64) {
		record := raw[40+72*index:]
		record[8], record[13] = first, last
		binary.BigEndian.PutUint64(record[48:], up)
		binary.BigEndian.PutUint64(record[64:], down)
	}
	put(0, 2, 1, 5, 7)
	put(1, 2, 2, 2, 9)
	put(2, 2, 1, 3, 11)
	put(3, 0, 0, 41, 42)
	put(4, 1, 1, 43, 44)
	want := map[string]Traffic{a: {Upload: 8, Download: 18}, b: {Upload: 2, Download: 9}}
	for name, data := range map[string][]byte{"20240229.db": raw, "20240229.db.gz": gzipDailyFile(t, raw)} {
		dir, _ := writeDailyFile(t, name, data)
		before, err := inspectTrafficFile(t.Context(), dir, day, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		for reason, rows := range map[string]map[string]Traffic{
			"empty":          {},
			"missing MAC":    {a: want[a]},
			"missing record": {a: {Upload: 5, Download: 7}, b: want[b]},
			"extra MAC":      {a: want[a], b: want[b], "02:00:00:00:00:03": {}},
			"swapped":        {a: {Upload: 18, Download: 8}, b: want[b]},
			"overcount":      {a: {Upload: 8, Download: 19}, b: want[b]},
		} {
			if _, err := inspectTrafficFile(t.Context(), dir, day, "", rows); err == nil {
				t.Errorf("%s: accepted %s", name, reason)
			}
		}
		after, err := inspectTrafficFile(t.Context(), dir, day, "", want)
		if err != nil || after != before {
			t.Fatalf("%s: verified archive mismatch, %v", name, err)
		}
	}
	// 加到最大值后再加 3, 验证器应当拒绝回绕后的字节数.
	put(0, 2, 1, ^uint64(0), 7)
	dir, _ := writeDailyFile(t, "20240229.db", raw)
	want[a] = Traffic{Upload: 2, Download: 18}
	if _, err := inspectTrafficFile(t.Context(), dir, day, "", want); err == nil {
		t.Fatal("accepted wrapped total")
	}
}
