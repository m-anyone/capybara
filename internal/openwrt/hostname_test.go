package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidHostname(t *testing.T) {
	for _, name := range []string{"r", "0", "Flint-2", "1--2", strings.Repeat("a", 63)} {
		if !ValidHostname(name) {
			t.Errorf("rejected %q", name)
		}
	}
	c := testClient(t)
	for _, name := range []string{"", "-", "-abc", "abc-", "a.b", "a_b", "路由器", "a\n", " a", "a ", "a\x00b", "$(id)", strings.Repeat("a", 64)} {
		if ValidHostname(name) || !errors.Is(c.SetHostname(t.Context(), HostnameState{Hostname: "old"}, name), ErrInvalidHostname) {
			t.Errorf("accepted %q", name)
		}
	}
}

func hostnameFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hostname")
	if err := os.WriteFile(path, []byte(name+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkHostname(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want+"\n" {
		t.Fatalf("runtime hostname: %q, %v", got, err)
	}
}

func TestHostnameState(t *testing.T) {
	for _, value := range []HostnameState{{"old.name", ""}, {"OpenWrt", "router.test"}, {"dev", "设备"}} {
		if !value.Valid() {
			t.Fatalf("valid existing hostname: %+v", value)
		}
	}
	for _, value := range []HostnameState{{}, {"a\n", ""}, {"a", "a\x00b"}, {strings.Repeat("a", 65), ""}, {"a", strings.Repeat("a", 254)}} {
		if value.Valid() {
			t.Fatalf("accepted invalid snapshot: %+v", value)
		}
	}
}

func TestHostnameRead(t *testing.T) {
	c := testClient(t)
	for _, raw := range []string{"null", "{}", `{"hostname":"example","pending":false}`, `{"hostname":"a","configured":""}`, `{"hostname":"","configured":"","pending":false}`} {
		c.run = func(cmd *exec.Cmd) error {
			_, err := cmd.Stdout.Write([]byte(raw))
			return err
		}
		if _, err := c.Hostname(t.Context()); err == nil {
			t.Fatalf("accepted incomplete response %s", raw)
		}
	}
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path != "/usr/bin/ucode" || cmd.Args[2] != hostnameReadCode || cmd.Stdin != nil {
			t.Fatal("unexpected command")
		}
		_, err := cmd.Stdout.Write([]byte(`{"hostname":"live","configured":"saved","pending":true}`))
		return err
	}
	want := HostnameState{"live", "saved"}
	if got, err := c.Hostname(t.Context()); err != nil || got != want {
		t.Fatalf("read: %+v %v", got, err)
	}
	if err := c.SetHostname(t.Context(), want, "new"); !errors.Is(err, ErrHostnamePending) {
		t.Fatalf("pending changes: %v", err)
	}
}

func TestHostnameWriteSerialization(t *testing.T) {
	first, second := testClient(t), testClient(t)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	before := HostnameState{"original", "original"}
	first.run = func(cmd *exec.Cmd) error {
		if cmd.Args[2] == hostnameWriteCode {
			close(started)
			<-release
			return context.DeadlineExceeded
		}
		return json.NewEncoder(cmd.Stdout).Encode(map[string]any{"hostname": "original", "configured": "original", "pending": false})
	}
	go func() { done <- first.SetHostname(t.Context(), before, "first") }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first write failed early: %v", err)
	}
	// 等待中的读写取消时, 第一次写入仍独占核对所需的锁.
	second.run = func(*exec.Cmd) error { t.Fatal("interleaved hostname command"); return nil }
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := second.SetHostname(ctx, before, "second")
	_, readErr := second.Hostname(ctx)
	close(release)
	firstErr := <-done
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(readErr, context.DeadlineExceeded) || firstErr != errUnavailable {
		t.Fatalf("concurrent access: %v, %v, %v", firstErr, err, readErr)
	}
}
