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
		{nil, "session-ttl=72h0m0s\nmax-sessions=64\nport=8080\n"},
		{[]string{"-session-ttl", "90s"}, "session-ttl=1m30s\nmax-sessions=64\nport=8080\n"},
		{[]string{"-port", "09090"}, "session-ttl=1m30s\nmax-sessions=64\nport=9090\n"},
		{[]string{"-max-sessions=1"}, "session-ttl=1m30s\nmax-sessions=1\nport=9090\n"},
		{[]string{"-session-ttl=72h", "-max-sessions", "1024", "-port=65535"}, "session-ttl=72h0m0s\nmax-sessions=1024\nport=65535\n"},
		{nil, "session-ttl=72h0m0s\nmax-sessions=1024\nport=65535\n"},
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
		{"-port", "-1"}, {"-port=0"}, {"-port=22"}, {"-port=65536"}, {"-port=1.5"}, {"-port=0x1234"},
		{"-session-ttl=1m", "-port=6000"}, {"-max-sessions=0", "-port=9000"},
	} {
		if err := configure(t.Context(), db, args, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
		after, err := db.Settings(t.Context())
		if err != nil || after != before {
			t.Fatalf("%v: got %+v, %v, want %+v", args, after, err, before)
		}
		if port, err := db.Port(t.Context()); err != nil || port != store.DefaultPort {
			t.Fatalf("%v: port=%d, %v", args, port, err)
		}
	}
}
