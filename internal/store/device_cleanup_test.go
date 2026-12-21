package store

import (
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func checkDeviceCleanups(t *testing.T, db *Store, want ...DeviceCleanup) {
	t.Helper()
	if got, err := db.DeviceCleanups(t.Context()); err != nil || !slices.Equal(got, want) {
		t.Fatalf("cleanup tasks: %+v, %v, want %+v", got, err, want)
	}
}

func TestDeviceCleanupConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	stores := []*Store{openStore(t, path), openStore(t, path)}
	jobs := []DeviceCleanup{
		{MAC: "02:11:22:33:44:55", Upload: 10},
		{MAC: "02:11:22:33:44:56", Hostname: "printer"},
	}
	// 两个连接反向登记相同的两台设备. 每个 MAC 都应成功一次.
	var created [2][2]bool
	var group sync.WaitGroup
	for i, db := range stores {
		group.Go(func() {
			for _, j := range []int{i, 1 - i} {
				ok, err := db.BeginDeviceCleanup(t.Context(), jobs[j])
				if err != nil {
					t.Error(err)
				}
				created[i][j] = ok
			}
		})
	}
	group.Wait()
	for i := range jobs {
		if created[0][i] == created[1][i] {
			t.Fatalf("job %d: created %+v", i, created)
		}
	}
	checkDeviceCleanups(t, stores[0], jobs...)
}

func TestDeviceCleanupRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	ctx := t.Context()
	seen := DeviceHistory{MAC: "02:11:22:33:44:55", LastSeen: 100, Connection: "wifi", Addresses: []string{}}
	start := DeviceCleanup{MAC: seen.MAC, LastSeen: seen.LastSeen, Hostname: "desk", IP: "192.168.1.2", Upload: 10, Download: 20, ProxyRevision: "aabbccddeeff11223344556677889900"}
	pending := start
	pending.IP = ""
	done := DeviceCleanup{MAC: start.MAC, LastSeen: start.LastSeen}
	t.Run("start", func(t *testing.T) {
		db := openStore(t, path)
		if err := db.RecordDeviceHistory(ctx, []DeviceHistory{seen}); err != nil {
			t.Fatal(err)
		}
		for _, version := range []int64{0, seen.LastSeen - 1, seen.LastSeen + 1} {
			stale := start
			stale.LastSeen = version
			if ok, err := db.BeginDeviceCleanup(ctx, stale); err != nil || ok {
				t.Fatalf("accepted wrong history version %d: %v, %v", version, ok, err)
			}
		}
		if ok, err := db.BeginDeviceCleanup(ctx, start); err != nil || !ok {
			t.Fatalf("begin: %v, %v", ok, err)
		}
		if ok, err := db.AdvanceDeviceCleanup(ctx, start, pending); err != nil || !ok {
			t.Fatalf("advance: %v, %v", ok, err)
		}
	})
	t.Run("resume", func(t *testing.T) {
		db := openStore(t, path)
		checkDeviceCleanups(t, db, pending)
		stale := pending
		stale.ProxyRevision = ""
		if ok, err := db.AdvanceDeviceCleanup(ctx, stale, done); err != nil || ok {
			t.Fatalf("stale proxy revision: %v, %v", ok, err)
		}
		if ok, err := db.BeginDeviceCleanup(ctx, start); err != nil || ok {
			t.Fatalf("replaced pending job: %v, %v", ok, err)
		}
		if ok, err := db.AdvanceDeviceCleanup(ctx, start, done); err != nil || ok {
			t.Fatalf("stale progress: %v, %v", ok, err)
		}
		for _, forget := range []bool{true, false} {
			if ok, err := db.FinishDeviceCleanup(ctx, start, forget); err != nil || ok {
				t.Fatalf("stale finish: %v, %v", ok, err)
			}
		}
		if ok, err := db.AdvanceDeviceCleanup(ctx, pending, done); err != nil || !ok {
			t.Fatalf("advance after restart: %v, %v", ok, err)
		}
		// 第二次中断发生在删除历史时. 任务和历史必须同时回滚.
		if _, err := db.db.Exec(`CREATE TEMP TRIGGER interrupt_cleanup BEFORE DELETE ON device_history
			BEGIN SELECT raise(FAIL,'interrupted'); END;`); err != nil {
			t.Fatal(err)
		}
		if ok, err := db.FinishDeviceCleanup(ctx, done, true); err == nil || ok {
			t.Fatalf("interruption: %v, %v", ok, err)
		}
		checkDeviceCleanups(t, db, done)
		checkDeviceHistory(t, db, seen)
	})
	db := openStore(t, path)
	checkDeviceCleanups(t, db, done)
	if ok, err := db.FinishDeviceCleanup(ctx, done, true); err != nil || !ok {
		t.Fatalf("finish: %v, %v", ok, err)
	}
	if ok, err := db.FinishDeviceCleanup(ctx, done, true); err != nil || ok {
		t.Fatalf("repeat finish: %v, %v", ok, err)
	}
	checkDeviceCleanups(t, db)
	checkDeviceHistory(t, db)
}

func TestDeviceCleanupReconnect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	db, other := openStore(t, path), openStore(t, path)
	ctx := t.Context()
	seen := DeviceHistory{MAC: "02:11:22:33:44:55", LastSeen: 100, Connection: "wired", Addresses: []string{}}
	if err := db.RecordDeviceHistory(ctx, []DeviceHistory{seen}); err != nil {
		t.Fatal(err)
	}
	a := DeviceCleanup{MAC: seen.MAC, LastSeen: seen.LastSeen, Hostname: "desk"}
	b := DeviceCleanup{MAC: "02:11:22:33:44:56", IP: "192.168.1.3"}
	for _, c := range []DeviceCleanup{a, b} {
		if _, err := db.SetDeviceAlias(ctx, c.MAC, "", "电脑"); err != nil {
			t.Fatal(err)
		}
		if ok, err := db.BeginDeviceCleanup(ctx, c); err != nil || !ok {
			t.Fatalf("begin: %+v, %v, %v", c, ok, err)
		}
		if _, err := other.SetDeviceAlias(ctx, c.MAC, "电脑", "书房电脑"); !errors.Is(err, ErrDeviceAliasPending) {
			t.Fatalf("edit during cleanup: %v", err)
		}
	}
	checkDeviceCleanups(t, db, a, b)
	if ok, err := other.DeleteDeviceRecord(ctx, a.MAC, seen.LastSeen, "电脑"); err != nil || ok {
		t.Fatalf("direct deletion bypassed cleanup: %v, %v", ok, err)
	}
	seen.LastSeen++
	if err := other.RecordDeviceHistory(ctx, []DeviceHistory{seen}); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.AdvanceDeviceCleanup(ctx, a, DeviceCleanup{MAC: a.MAC, LastSeen: a.LastSeen}); err != nil || ok {
		t.Fatalf("advanced after reconnect: %v, %v", ok, err)
	}
	if ok, err := db.FinishDeviceCleanup(ctx, a, true); err != nil || ok {
		t.Fatalf("forgot reconnected device: %v, %v", ok, err)
	}
	if ok, err := db.FinishDeviceCleanup(ctx, a, false); err != nil || !ok {
		t.Fatalf("cancel: %v, %v", ok, err)
	}
	checkDeviceCleanups(t, db, b)
	if ok, err := db.FinishDeviceCleanup(ctx, b, true); err != nil || !ok {
		t.Fatalf("finish config-only device: %v, %v", ok, err)
	}
	checkDeviceAliases(t, db, map[string]string{a.MAC: "电脑"})
	checkDeviceHistory(t, db, seen)
	checkDeviceCleanups(t, db)
}

func TestDeviceCleanupProtectsOriginalValues(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "data", "test.db"))
	ctx := t.Context()
	c := DeviceCleanup{MAC: "02:11:22:33:44:55", Hostname: "desk", Download: 20}
	if ok, err := db.BeginDeviceCleanup(ctx, c); err != nil || !ok {
		t.Fatalf("begin: %v, %v", ok, err)
	}
	for _, modify := range []func(*DeviceCleanup){
		func(d *DeviceCleanup) { d.MAC = "02:11:22:33:44:56" },
		func(d *DeviceCleanup) { d.LastSeen++ },
		func(d *DeviceCleanup) { d.Hostname = "new" },
		func(d *DeviceCleanup) { d.IP = "192.168.1.9" },
		func(d *DeviceCleanup) { d.Upload = 10 },
		func(d *DeviceCleanup) { d.Download = 21 },
	} {
		after := c
		modify(&after)
		if ok, err := db.AdvanceDeviceCleanup(ctx, c, after); err == nil || ok {
			t.Fatalf("changed original values: %+v, %v, %v", after, ok, err)
		}
		if ok, err := db.FinishDeviceCleanup(ctx, after, false); err != nil || ok {
			t.Fatalf("cancel with changed fields: %+v, %v, %v", after, ok, err)
		}
	}
	checkDeviceCleanups(t, db, c)
	// 只有配置的设备首次上线后, 旧任务的零值时间也应触发冲突.
	if err := db.RecordDeviceHistory(ctx, []DeviceHistory{{MAC: c.MAC, LastSeen: 1}}); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.FinishDeviceCleanup(ctx, c, true); err != nil || ok {
		t.Fatalf("forgot newly connected device: %v, %v", ok, err)
	}
	checkDeviceCleanups(t, db, c)
}

// 由旧版创建的待清理任务在迁移后继续执行, 保留原有进度.
func TestDeviceCleanupProxyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.db")
	job := DeviceCleanup{MAC: "02:11:22:33:44:55", Hostname: "desk"}
	t.Run("old", func(t *testing.T) {
		db := openStore(t, path)
		if ok, err := db.BeginDeviceCleanup(t.Context(), job); err != nil || !ok {
			t.Fatal(err)
		}
		if _, err := db.db.Exec("ALTER TABLE device_cleanups DROP COLUMN proxy_revision"); err != nil {
			t.Fatal(err)
		}
	})
	db := openStore(t, path)
	checkDeviceCleanups(t, db, job)
	if ok, err := db.FinishDeviceCleanup(t.Context(), job, false); err != nil || !ok {
		t.Fatal(err)
	}
}
