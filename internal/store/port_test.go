package store

import (
	"path/filepath"
	"testing"
)

func TestPort(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "private", "capybara.db")
	db := openStore(t, path)
	if got, err := db.Port(ctx); err != nil || got != 8080 {
		t.Fatalf("default port: %d, %v", got, err)
	}
	for _, port := range []int{2, 80, 443, 8080, 65535} {
		if err := db.SetPort(ctx, port); err != nil {
			t.Fatalf("set port %d: %v", port, err)
		}
		if got, err := db.Port(ctx); err != nil || got != port {
			t.Fatalf("port: %d, %v, want %d", got, err, port)
		}
	}
	for _, port := range []int{-1, 0, 1, 22, 53, 554, 5061, 6000, 6668, 10080, 65536} {
		if db.SetPort(ctx, port) == nil {
			t.Fatalf("accepted invalid port %d", port)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openStore(t, path)
	if got, err := db.Port(ctx); err != nil || got != 65535 {
		t.Fatalf("reopened port: %d, %v", got, err)
	}
	// 旧版文件可更改会话设置, 本机原有的自定义端口保持生效.
	legacy := snapshot(t, db)
	legacy.Port, legacy.MaxSessions = 0, 3
	if err := db.ImportConfig(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, db); got.Port != 65535 || got.MaxSessions != 3 {
		t.Fatalf("legacy import: %+v", got)
	}
}
