package openwrt

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
		if ValidHostname(name) || !errors.Is(c.SetHostname(t.Context(), name), ErrInvalidHostname) {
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

func TestSetHostname(t *testing.T) {
	for _, tc := range []struct {
		name, previous, want string
		fail                 bool
	}{
		{"apply", "OpenWrt", "Flint-2", false},
		{"already live", "Flint-2", "Flint-2", false},
		{"rollback", "old-device", "old-device", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t)
			path := hostnameFile(t, tc.previous)
			calls := 0
			c.run = func(cmd *exec.Cmd) error {
				calls++
				checkHostname(t, path, "Flint-2")
				if cmd.Path != "/usr/bin/ucode" || !slices.Equal(cmd.Args, []string{cmd.Path, "-e", hostnameCode}) {
					t.Fatal("unexpected ucode command")
				}
				input, err := io.ReadAll(cmd.Stdin)
				if err != nil || string(input) != "Flint-2" {
					t.Fatal("expected hostname on stdin")
				}
				if tc.fail {
					return errors.New("commit failed")
				}
				return nil
			}
			err := c.setHostname(t.Context(), "Flint-2", path)
			if calls != 1 || (tc.fail && err != errUnavailable) || (!tc.fail && err != nil) {
				t.Fatalf("set hostname: %v, calls: %d", err, calls)
			}
			checkHostname(t, path, tc.want)
		})
	}
}

func TestHostnameWriteSerialization(t *testing.T) {
	path := hostnameFile(t, "original")
	first, second := testClient(t), testClient(t)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	first.run = func(*exec.Cmd) error {
		close(started)
		<-release
		return errors.New("commit failed")
	}
	go func() { done <- first.setHostname(t.Context(), "first", path) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first write failed early: %v", err)
	}
	// 等待中的写入取消时, 第一次写入仍独占回滚所需的旧值.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := second.setHostname(ctx, "second", path)
	close(release)
	firstErr := <-done
	if !errors.Is(err, context.DeadlineExceeded) || firstErr != errUnavailable {
		t.Fatalf("concurrent writes: %v, %v", firstErr, err)
	}
	checkHostname(t, path, "original")
}

func TestHostnameReadFailure(t *testing.T) {
	c := testClient(t)
	if err := c.setHostname(t.Context(), "test", filepath.Join(t.TempDir(), "missing")); err != errUnavailable {
		t.Fatalf("missing hostname: %v", err)
	}
}
