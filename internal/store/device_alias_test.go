package store

import (
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func checkDeviceAliases(t *testing.T, db *Store, want map[string]string) {
	t.Helper()
	if got, err := db.DeviceAliases(t.Context()); err != nil || !maps.Equal(got, want) {
		t.Fatalf("aliases: %v, %v, want %v", got, err, want)
	}
}

func TestDeviceAliasValidation(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	const mac = "02:11:22:33:44:55"
	limit := strings.Repeat("📺", 64)
	for _, bad := range []string{" 客厅", "书房\u3000", "\ufeffa", "a\ufeff", "a\nb", "a\u0085b", "a\u2028b", "a\u2029b", "\xff", limit + "电"} {
		for _, pair := range [][2]string{{"", bad}, {bad, ""}} {
			if _, err := db.SetDeviceAlias(t.Context(), mac, pair[0], pair[1]); !errors.Is(err, ErrInvalidDeviceAlias) {
				t.Fatalf("accepted %q: %v", pair, err)
			}
		}
	}
	if _, err := db.SetDeviceAlias(t.Context(), "ff:ff:ff:ff:ff:ff", "", "客厅"); !errors.Is(err, ErrInvalidDeviceAlias) {
		t.Fatalf("invalid MAC: %v", err)
	}
	if got, err := db.SetDeviceAlias(t.Context(), mac, "", limit); err != nil || got != limit {
		t.Fatalf("64 code points: %q, %v", got, err)
	}
	checkDeviceAliases(t, db, map[string]string{mac: limit})
}

func TestDeviceAliasConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	db, other := openStore(t, path), openStore(t, path)
	const mac, second = "02:11:22:33:44:55", "02:11:22:33:44:56"
	ctx := t.Context()
	// 两端都从空别名开始编辑. 后提交的一端应拿到已提交的别名供再次确认.
	names := [2]string{"书房 电脑", "客厅电视"}
	var group sync.WaitGroup
	var current [2]string
	var errs [2]error
	for i, conn := range []*Store{db, other} {
		group.Go(func() {
			current[i], errs[i] = conn.SetDeviceAlias(ctx, mac, "", names[i])
		})
	}
	group.Wait()
	first := 0
	if errs[0] != nil {
		first = 1
	}
	if errs[first] != nil || !errors.Is(errs[1-first], ErrDeviceAliasChanged) ||
		current[0] != names[first] || current[1] != names[first] {
		t.Fatalf("concurrent aliases: %q, %v", current, errs)
	}
	if _, err := db.SetDeviceAlias(ctx, second, "", names[1-first]); err != nil {
		t.Fatal(err)
	}
	if _, err := other.SetDeviceAlias(ctx, mac, names[first], names[1-first]); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordDeviceHistory(ctx, []DeviceHistory{{MAC: mac, Hostname: "tv", LastSeen: 100}}); err != nil {
		t.Fatal(err)
	}
	checkDeviceAliases(t, db, map[string]string{mac: names[1-first], second: names[1-first]})
	if _, err := db.SetDeviceAlias(ctx, mac, names[1-first], ""); err != nil {
		t.Fatal(err)
	}
	checkDeviceAliases(t, other, map[string]string{second: names[1-first]})
	for _, m := range []string{mac, second} {
		if found, err := db.HasDeviceRecord(ctx, m); err != nil || !found {
			t.Fatalf("lookup %s: %v, %v", m, found, err)
		}
	}
	if ok, err := db.DeleteDeviceRecord(ctx, second, 0, names[1-first]); err != nil || !ok {
		t.Fatalf("forget alias-only device: %v, %v", ok, err)
	}
	if found, err := other.HasDeviceRecord(ctx, second); err != nil || found {
		t.Fatalf("forgotten device: %v, %v", found, err)
	}
}

func TestDeviceAliasDeletion(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	ctx := t.Context()
	seen := DeviceHistory{MAC: "02:11:22:33:44:55", LastSeen: 100, Connection: "wired", Addresses: []string{}}
	if err := db.RecordDeviceHistory(ctx, []DeviceHistory{seen}); err != nil {
		t.Fatal(err)
	}
	const alias = "书房电脑"
	if _, err := db.SetDeviceAlias(ctx, seen.MAC, "", alias); err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{"", "旧名称"} {
		if ok, err := db.DeleteDeviceRecord(ctx, seen.MAC, seen.LastSeen, old); err != nil || ok {
			t.Fatalf("stale alias: %v, %v", ok, err)
		}
	}
	if ok, err := db.DeleteDeviceRecord(ctx, seen.MAC, 0, alias); err != nil || ok {
		t.Fatalf("new history: %v, %v", ok, err)
	}
	// 删除历史后若别名清理中断, 整个事务回滚. 再次确认后两项一起清除.
	if _, err := db.db.Exec(`CREATE TEMP TRIGGER interrupt_alias BEFORE DELETE ON device_aliases
		BEGIN SELECT raise(FAIL,'interrupted'); END;`); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.DeleteDeviceRecord(ctx, seen.MAC, seen.LastSeen, alias); err == nil || ok {
		t.Fatalf("interruption: %v, %v", ok, err)
	}
	checkDeviceHistory(t, db, seen)
	checkDeviceAliases(t, db, map[string]string{seen.MAC: alias})
	if _, err := db.db.Exec("DROP TRIGGER interrupt_alias"); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.DeleteDeviceRecord(ctx, seen.MAC, seen.LastSeen, alias); err != nil || !ok {
		t.Fatalf("retry: %v, %v", ok, err)
	}
	checkDeviceHistory(t, db)
	checkDeviceAliases(t, db, nil)
}
