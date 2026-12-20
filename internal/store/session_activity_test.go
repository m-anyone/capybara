package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func sessionCount(t *testing.T, db *Store, want int) {
	t.Helper()
	var got int
	if err := db.db.QueryRow("SELECT count(*) FROM sessions").Scan(&got); err != nil || got != want {
		t.Fatalf("sessions: %d, %v, want %d", got, err, want)
	}
}

func TestSessionMaintenance(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "private", "capybara.db"))
	began := time.Unix(1700000000, 0)
	now := began
	s.now = func() time.Time { return now }
	ctx := t.Context()
	key := [32]byte{9}
	id, ttl, err := s.Create(ctx, "", key)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Create(ctx, "", key); err != nil {
		t.Fatal(err)
	}
	// 高频刷新合并为一条待写记录. 更改设置仅影响下一次登录.
	if err := s.SetSettings(ctx, Settings{SessionTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 90; i++ {
		now = began.Add(time.Duration(i) * time.Second)
		if got, err := s.Access(ctx, id, key); err != nil || got != ttl {
			t.Fatalf("refresh: %v, %v", got, err)
		}
	}
	var persisted int64
	if err := s.db.QueryRow("SELECT max(last_access_at) FROM sessions").Scan(&persisted); err != nil || persisted != began.Unix() || len(s.sessions.pending) != 1 {
		t.Fatalf("unexpected activity writes: %d, %v", persisted, err)
	}
	now = began.Add(ttl)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if s.MaintainSessions(canceled) == nil || len(s.sessions.pending) != 1 {
		t.Fatal("failed flush lost pending activity")
	}
	if err := s.MaintainSessions(ctx); err != nil {
		t.Fatal(err)
	}
	sessionCount(t, s, 1)
	now = now.Add(90 * time.Second)
	if err := s.MaintainSessions(ctx); err != nil {
		t.Fatal(err)
	}
	sessionCount(t, s, 0)
	checkSession(t, s, id, key, false)
}

func TestSessionActivityPersistence(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	path := filepath.Join(dir, "capybara.db")
	s := openStore(t, path)
	start := time.Unix(1700000000, 0)
	now := start
	s.now = func() time.Time { return now }
	ctx, key := t.Context(), [32]byte{1}
	id, ttl, err := s.Create(ctx, "", key)
	if err != nil {
		t.Fatal(err)
	}
	// 长时间空闲后的首次访问立即持久化. 随后的访问在升级快照和正常关闭时写入.
	now = start.Add(71 * time.Hour)
	checkSession(t, s, id, key, true)
	var saved int64
	if err := s.db.QueryRow("SELECT last_access_at FROM sessions").Scan(&saved); err != nil || saved != now.Unix() {
		t.Fatalf("durable access: %d, %v", saved, err)
	}
	now = now.Add(time.Minute)
	checkSession(t, s, id, key, true)
	snapshot := filepath.Join(dir, "upgrade.db")
	if err := saveSnapshot(ctx, s, snapshot); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	checkSession(t, s, id, key, true)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{snapshot, path} {
		db := openStore(t, file)
		last := now
		if file == snapshot {
			last = last.Add(-time.Minute)
		}
		db.now = func() time.Time { return last.Add(ttl - time.Second) }
		checkSession(t, db, id, key, true)
	}
}

func TestPendingAccessCannotRestoreRevokedSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "capybara.db")
	s := openStore(t, path)
	other := openStore(t, path)
	now := time.Now()
	s.now = func() time.Time { return now }
	key := [32]byte{1}
	for _, revoke := range []func(string){
		func(id string) { checkSession(t, s, id, [32]byte{2}, false) },
		func(id string) {
			if err := other.Revoke(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		},
	} {
		id, _, err := s.Create(t.Context(), "", key)
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
		checkSession(t, s, id, key, true)
		revoke(id)
		if err := s.MaintainSessions(t.Context()); err != nil {
			t.Fatal(err)
		}
		sessionCount(t, s, 0)
	}
}
