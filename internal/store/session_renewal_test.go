package store

import (
	"bytes"
	"crypto/sha256"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"capybara/internal/diagnostics"
)

func TestSessionRenewalBackoff(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "private", "capybara.db"))
	var logs bytes.Buffer
	ctx := diagnostics.New(&logs, &logs).Context(t.Context())
	now := time.Unix(1700000000, 0)
	s.now = func() time.Time { return now }
	version := [32]byte{1}
	login := func() string {
		t.Helper()
		id, _, err := s.Create(ctx, "", version)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	desktop, phone := login(), login()
	queryOnly := func(value string) {
		t.Helper()
		if _, err := s.db.Exec("PRAGMA query_only=" + value); err != nil {
			t.Fatal(err)
		}
	}
	deferred := func(id string) {
		t.Helper()
		if ttl, err := s.Access(ctx, id, version); ttl != 0 || err != ErrSessionRenewal {
			t.Fatalf("renewal at %v: ttl=%v, err=%v", now, ttl, err)
		}
	}
	// 手机已有一次正常刷新. 只读期间的访问沿用该次确认的到期时间.
	now = now.Add(299 * time.Second)
	checkSession(t, s, phone, version, true)
	confirmed := now
	now = now.Add(time.Second)
	for _, seconds := range []int{5, 10, 20, 40, 60, 60} {
		queryOnly("ON")
		deferred(desktop)
		// 在重试时刻前一秒解除只读. 另一个浏览器共用退避时间.
		queryOnly("OFF")
		now = now.Add(time.Duration(seconds-1) * time.Second)
		deferred(phone)
		now = now.Add(time.Second)
	}
	if ttl, err := s.Access(ctx, desktop, version); err != nil || ttl != 72*time.Hour {
		t.Fatalf("recovery: ttl=%v, err=%v", ttl, err)
	}
	if err := s.MaintainSessions(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]time.Time{desktop: now, phone: confirmed} {
		var saved int64
		key := sha256.Sum256([]byte(id))
		if err := s.db.QueryRow("SELECT last_access_at FROM sessions WHERE id_hash=?", key[:]).Scan(&saved); err != nil || saved != want.Unix() {
			t.Fatalf("last access: %d, %v, want %d", saved, err, want.Unix())
		}
	}
	output := logs.String()
	for _, field := range []string{`"level":"WARN"`, `"result":"retry"`, `"reason":"database"`, `"result":"recovered"`} {
		if strings.Count(output, field) != 1 {
			t.Fatalf("expected one %s in renewal log", field)
		}
	}
	if strings.Contains(output, desktop) || strings.Contains(output, phone) {
		t.Fatal("session token in log")
	}
	// 新一次故障重新从 5 秒开始.
	now = now.Add(5 * time.Minute)
	queryOnly("ON")
	deferred(desktop)
	queryOnly("OFF")
	now = now.Add(5 * time.Second)
	checkSession(t, s, desktop, version, true)
}

func TestSessionRenewalMaintenanceFailure(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "private", "capybara.db"))
	now := time.Unix(1700000000, 0)
	s.now = func() time.Time { return now }
	ctx, version := t.Context(), [32]byte{1}
	id, ttl, err := s.Create(ctx, "", version)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	checkSession(t, s, id, version, true)
	expires := now.Add(ttl)
	if _, err := s.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if s.MaintainSessions(ctx) == nil {
		t.Fatal("expected batch write failure")
	}
	now = now.Add(time.Second)
	if _, err := s.Access(ctx, id, version); err != ErrSessionRenewal {
		t.Fatalf("access after failed flush: %v", err)
	}
	if _, err := s.db.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4 * time.Second)
	if err := s.MaintainSessions(ctx); err != nil || len(s.sessions.pending) != 0 {
		t.Fatalf("batch recovery: %v", err)
	}
	now = expires
	checkSession(t, s, id, version, false)
}
