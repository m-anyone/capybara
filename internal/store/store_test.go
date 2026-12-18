package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openStore(t *testing.T, path string) *Store {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func TestReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private data", "capybara.db")
	cfg := Settings{SessionTTL: 90 * time.Second, MaxSessions: 3}
	shadow := []byte("$fixture$private-root-password-field")
	version := sha256.Sum256(shadow)
	var cookie string
	// 子测试结束时关闭 SQLite, 确保后续读取来自磁盘.
	t.Run("create", func(t *testing.T) {
		db := openStore(t, path)
		if got, err := db.Settings(t.Context()); err != nil || got != (Settings{72 * time.Hour, 64}) {
			t.Fatalf("defaults: %+v, %v", got, err)
		}
		if err := db.SetSettings(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
		id, ttl, err := db.Create(t.Context(), "", version)
		if err != nil || id == "" || ttl != cfg.SessionTTL {
			t.Fatalf("create: ttl=%v, err=%v", ttl, err)
		}
		cookie = id
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range [][]byte{shadow, []byte(cookie), version[:], []byte(hex.EncodeToString(version[:]))} {
		if bytes.Contains(data, secret) {
			t.Fatal("database contains a raw credential or session secret")
		}
	}
	for name, want := range map[string]os.FileMode{filepath.Dir(path): 0700, path: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("expected %s mode %o, got %v, %v", name, want, info, err)
		}
	}
	db := openStore(t, path)
	if got, err := db.Settings(t.Context()); err != nil || got != cfg {
		t.Fatalf("reopen: %+v, %v", got, err)
	}
	checkSession(t, db, cookie, version, true)
}

func TestRejectUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for name, setup := range map[string]func(string) error{
		"link":      func(p string) error { return os.Symlink(target, p) },
		"hardlink":  func(p string) error { return os.Link(target, p) },
		"directory": func(p string) error { return os.Symlink(dir, p) },
		"shared": func(p string) error {
			if err := os.Mkdir(p, 0700); err != nil {
				return err
			}
			return os.Chmod(p, 0755)
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			if err := setup(path); err != nil {
				t.Fatal(err)
			}
			if name == "directory" || name == "shared" {
				path = filepath.Join(path, "capybara.db")
			}
			if db, err := Open(path); err == nil {
				db.Close()
				t.Fatal("accepted unsafe path")
			}
		})
	}
	if data, err := os.ReadFile(target); err != nil || len(data) != 0 {
		t.Fatal("link target changed")
	}
}
