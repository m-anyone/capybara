package openwrt

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const checkpointTestMAC = "02:00:00:00:00:AB"

func checkpointTestData(t *testing.T, extra Traffic) []byte {
	t.Helper()
	data := dailyFixture(t, 3, false)
	put := func(i int, last byte, counts Traffic) {
		record := data[40+i*nlbwRecordSize:]
		record[8], record[13] = 2, last
		binary.BigEndian.PutUint64(record[48:], counts.Upload)
		binary.BigEndian.PutUint64(record[64:], counts.Download)
	}
	put(0, 0xab, Traffic{Upload: 5, Download: 7})
	put(1, 0xcd, Traffic{Upload: math.MaxUint64, Download: math.MaxUint64})
	put(2, 0xab, extra)
	return data
}

func TestNLBWCheckpointFile(t *testing.T) {
	const day, missing = "2024-02-29", "02:00:00:00:00:11"
	raw := checkpointTestData(t, Traffic{Upload: 3, Download: 11})
	for name, data := range map[string][]byte{"20240229.db": raw, "20240229.db.gz": gzipDailyFile(t, raw)} {
		t.Run(name, func(t *testing.T) {
			dir, path := writeDailyFile(t, name, data)
			for _, tc := range []struct {
				mac  string
				want Traffic
				ok   bool
			}{
				{checkpointTestMAC, Traffic{Upload: 8, Download: 18}, true},
				{checkpointTestMAC, Traffic{Upload: 6, Download: 12}, true},
				{checkpointTestMAC, Traffic{Upload: 9}, false},
				{checkpointTestMAC, Traffic{Download: 19}, false},
				{missing, Traffic{}, true},
				{missing, Traffic{Upload: 1}, false},
				{missing, Traffic{Download: 1}, false},
				{"00:00:00:00:00:00", Traffic{}, false},
				{"invalid", Traffic{}, false},
			} {
				err := verifyTrafficCheckpoint(t.Context(), dir, day, tc.mac, tc.want)
				if (err == nil) != tc.ok {
					t.Errorf("mac %s baseline %+v: %v", tc.mac, tc.want, err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := verifyTrafficCheckpoint(ctx, dir, day, checkpointTestMAC, Traffic{}); !errors.Is(err, context.Canceled) {
				t.Errorf("canceled: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) || managedTrafficDir(dir) {
				t.Fatalf("custom database changed: %v", err)
			}
		})
	}
}

func TestNLBWCheckpointFileRejectsDamagedData(t *testing.T) {
	raw := checkpointTestData(t, Traffic{})
	badCRC := gzipDailyFile(t, raw)
	badCRC[len(badCRC)-8] ^= 1
	wrongDay := bytes.Clone(raw)
	binary.BigEndian.PutUint32(wrongDay[8:], 20240228)
	for name, data := range map[string][]byte{
		"overflow upload":   checkpointTestData(t, Traffic{Upload: math.MaxUint64}),
		"overflow download": checkpointTestData(t, Traffic{Download: math.MaxUint64}),
		"wrong day":         wrongDay,
		"truncated":         raw[:len(raw)-1],
		"trailing":          append(bytes.Clone(raw), 0),
		"checksum":          badCRC,
	} {
		t.Run(name, func(t *testing.T) {
			file := "20240229.db"
			if name == "checksum" {
				file += ".gz"
			}
			dir, _ := writeDailyFile(t, file, data)
			if err := verifyTrafficCheckpoint(t.Context(), dir, "2024-02-29", checkpointTestMAC, Traffic{}); err == nil {
				t.Fatal("accepted damaged data with zero baseline")
			}
		})
	}
}

func TestNLBWCheckpointFileTrust(t *testing.T) {
	check := func(dir string) error {
		return verifyTrafficCheckpoint(t.Context(), dir, "2024-02-29", checkpointTestMAC, Traffic{})
	}
	dir, path := writeDailyFile(t, "20240229.db", dailyFixture(t, 0, false))
	if err := check(dir); err != nil {
		t.Fatalf("empty database: %v", err)
	}
	if err := check(dir + "/../nlbwmon-data"); err == nil {
		t.Fatal("accepted relative path components")
	}
	if err := os.Symlink(dir, dir+".link"); err != nil {
		t.Fatal(err)
	}
	if err := check(dir + ".link"); err == nil {
		t.Fatal("accepted directory symlink")
	}
	if err := os.Link(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	if err := check(dir); err == nil {
		t.Fatal("accepted hardlinked database")
	}
	if err := check(t.TempDir()); err == nil {
		t.Fatal("accepted missing database")
	}
}

// 用固定次序模拟 nlbwmon 在读取后、同步前替换文件, 也覆盖目录切换和原地写入.
func TestNLBWCheckpointFileChangedDuringSync(t *testing.T) {
	raw := checkpointTestData(t, Traffic{})
	for name, change := range map[string]func(string) error{
		"replaced": func(path string) error {
			if err := os.WriteFile(path+".new", raw, 0600); err != nil {
				return err
			}
			return os.Rename(path+".new", path)
		},
		"directory": func(path string) error {
			dir := filepath.Dir(path)
			if err := os.Rename(dir, dir+".old"); err != nil {
				return err
			}
			return os.Mkdir(dir, 0700)
		},
		"changed time": func(path string) error { return os.Chtimes(path, time.Time{}, time.Unix(1, 0)) },
		"changed size": func(path string) error { return os.Truncate(path, 0) },
		"two formats":  func(path string) error { return os.WriteFile(path+".gz", gzipDailyFile(t, raw), 0600) },
		"permissions":  func(path string) error { return os.Chmod(path, 0666) },
	} {
		t.Run(name, func(t *testing.T) {
			dir, path := writeDailyFile(t, "20240229.db", raw)
			s, err := openTrafficSnapshot(dir, "2024-02-29")
			if err != nil {
				t.Fatal(err)
			}
			defer s.close()
			if err := change(path); err != nil {
				t.Fatal(err)
			}
			if err := s.syncCheckpoint(t.Context()); err == nil {
				t.Fatal("accepted changed database")
			}
		})
	}
}
