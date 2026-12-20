package store

import (
	"path/filepath"
	"testing"
	"time"
)

func checkSession(t *testing.T, db *Store, id string, version [32]byte, want bool) {
	t.Helper()
	if got, err := db.Access(t.Context(), id, version); err != nil || (got > 0) != want {
		t.Fatalf("valid: got %t, %v, want %t", got > 0, err, want)
	}
}

func TestSessionLifecycle(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "private", "capybara.db"))
	ctx := t.Context()
	if err := db.SetSettings(ctx, Settings{SessionTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	version := [32]byte{1}
	now := time.Unix(1700000000, 0)
	db.now = func() time.Time { return now }
	login := func(old string) string {
		t.Helper()
		id, ttl, err := db.Create(ctx, old, version)
		if err != nil || ttl != time.Minute || id == "" || old == id {
			t.Fatalf("create: ttl=%v, err=%v", ttl, err)
		}
		return id
	}

	// 重新登录替换当前会话, 到期前访问后可跨过原到期时间.
	first := login("")
	next := login(first)
	checkSession(t, db, first, version, false)
	now = now.Add(59 * time.Second)
	checkSession(t, db, next, version, true)
	now = now.Add(time.Second)
	checkSession(t, db, next, version, true)
	now = now.Add(time.Minute)
	checkSession(t, db, next, version, false)

	// 账号凭据或系统时间恢复后, 已拒绝的会话仍然失效.
	id := login("")
	checkSession(t, db, id, [32]byte{2}, false)
	checkSession(t, db, id, version, false)
	id = login("")
	now = now.Add(-time.Second)
	checkSession(t, db, id, version, false)
	now = now.Add(time.Second)
	checkSession(t, db, id, version, false)

	login("")
	now = now.Add(time.Minute)
	id = login("") // 登录时回收过期记录.
	if err := db.Revoke(ctx, id); err != nil {
		t.Fatal(err)
	}
	checkSession(t, db, id, version, false)
}

func TestConcurrentSessions(t *testing.T) {
	// 两个连接并发登录后, 每个会话都能单独使用.
	path := filepath.Join(t.TempDir(), "private", "capybara.db")
	stores := []*Store{openStore(t, path), openStore(t, path)}
	const attempts = 70
	ctx := t.Context()
	start := make(chan struct{})
	results := make(chan string, attempts)
	for i := range attempts {
		go func() {
			<-start
			id, _, err := stores[i%2].Create(ctx, "", [32]byte{1})
			if err != nil {
				t.Error(err)
			}
			results <- id
		}()
	}
	close(start)
	seen := make(map[string]bool)
	for range attempts {
		id := <-results
		if id == "" || seen[id] {
			t.Fatal("missing or repeated session")
		}
		seen[id] = true
		checkSession(t, stores[0], id, [32]byte{1}, true)
	}
}
