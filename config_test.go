package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/store"
)

func openConfigStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "private", "capybara.db"))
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

func TestConfigure(t *testing.T) {
	db := openConfigStore(t)
	// 用连续调用确认每次更新都基于已持久化的配置.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "session-ttl=72h0m0s\nmax-sessions=64\n"},
		{[]string{"-session-ttl", "90s"}, "session-ttl=1m30s\nmax-sessions=64\n"},
		{[]string{"-max-sessions=1"}, "session-ttl=1m30s\nmax-sessions=1\n"},
		{[]string{"-session-ttl=72h", "-max-sessions", "1024"}, "session-ttl=72h0m0s\nmax-sessions=1024\n"},
		{nil, "session-ttl=72h0m0s\nmax-sessions=1024\n"},
	} {
		var out strings.Builder
		if err := configure(t.Context(), db, tc.args, &out); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if got := out.String(); got != tc.want {
			t.Fatalf("%v: got %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestConfigureRejectsInvalidUpdates(t *testing.T) {
	db := openConfigStore(t)
	before, err := db.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-session-ttl", "0"}, {"-session-ttl", "60.5s"}, {"-session-ttl", "72h1s"},
		{"-session-ttl", "15"}, {"-max-sessions", "0"}, {"-max-sessions", "1025"},
		{"-max-sessions", "1.5"}, {"-max-sessions"}, {"-unknown"},
		{"-session-ttl", "1m", "-max-sessions", "0"}, {"-max-sessions=2", "extra"},
	} {
		if err := configure(t.Context(), db, args, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
		after, err := db.Settings(t.Context())
		if err != nil || after != before {
			t.Fatalf("%v: got %+v, %v, want %+v", args, after, err, before)
		}
	}
}
