package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func checkSession(t *testing.T, db *Store, id string, version [32]byte, want bool) {
	t.Helper()
	if got, err := db.Valid(t.Context(), id, version); err != nil || got != want {
		t.Fatalf("valid: got %t, %v, want %t", got, err, want)
	}
}

func TestSessionLifecycle(t *testing.T) {
	db := openStore(t, filepath.Join(t.TempDir(), "private", "capybara.db"))
	ctx := t.Context()
	if err := db.SetSettings(ctx, Settings{SessionTTL: time.Minute, MaxSessions: 1}); err != nil {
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

	// 达到上限后仍可替换当前会话. 检查有效期时沿用签发时刻.
	first := login("")
	next := login(first)
	checkSession(t, db, first, version, false)
	now = now.Add(59 * time.Second)
	checkSession(t, db, next, version, true)
	now = now.Add(time.Second)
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
	id = login("") // 登录时回收过期记录释放容量.
	if err := db.Revoke(ctx, id); err != nil {
		t.Fatal(err)
	}
	checkSession(t, db, id, version, false)
}

func TestConcurrentSessionLimit(t *testing.T) {
	// 两个独立连接并发争用同一数据库, 验证容量检查和插入共用事务.
	path := filepath.Join(t.TempDir(), "private", "capybara.db")
	stores := []*Store{openStore(t, path), openStore(t, path)}
	const limit, attempts = 3, 16
	ctx := t.Context()
	if err := stores[0].SetSettings(ctx, Settings{SessionTTL: time.Hour, MaxSessions: limit}); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, attempts)
	for i := range attempts {
		go func() {
			<-start
			_, _, err := stores[i%2].Create(ctx, "", [32]byte{1})
			results <- err
		}()
	}
	close(start)
	successes := 0
	for range attempts {
		if err := <-results; err == nil {
			successes++
		} else if !errors.Is(err, ErrSessionLimit) {
			t.Error(err)
		}
	}
	if successes != limit {
		t.Fatalf("created %d sessions, want %d", successes, limit)
	}
}
