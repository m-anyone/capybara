package openwrt

import (
	"context"
	"crypto/sha256"

	"net/http"
	"os"

	"path/filepath"

	"testing"
)

func TestAccountVersion(t *testing.T) {
	c := testClient(t)
	want := sha256.Sum256([]byte("$mock$hash"))
	for _, line := range []string{testShadow, "root:$mock$hash:1234:0:99999:7:::\nuser2:!:0:"} {
		if err := os.WriteFile(c.shadowPath, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		if v, err := c.AccountVersion(); err != nil || v != want {
			t.Fatalf("account version: %v", err)
		}
	}
}

func TestUnusableAccount(t *testing.T) {
	c := testClient(t)
	for _, line := range []string{"", "nobody:x:", "root::", "root:!", "root:!!:", "root:!locked:", "root:*:", "root:x:", "root:truncated"} {
		if err := os.WriteFile(c.shadowPath, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		if v, err := c.Authenticate(t.Context(), testPassword); v != ([32]byte{}) || err != ErrUnauthorized {
			t.Fatalf("unusable account: %v", err)
		}
	}
	c.shadowPath = filepath.Join(t.TempDir(), "missing")
	if _, err := c.AccountVersion(); err != errUnavailable {
		t.Fatalf("unreadable shadow: %v", err)
	}
}

func TestInvalidPassword(t *testing.T) {
	c := testClient(t)
	for _, password := range []string{"", "prefix\x00suffix", "\xff"} {
		if _, err := c.Authenticate(t.Context(), password); err != ErrUnauthorized {
			t.Fatalf("password: %v", err)
		}
	}
}

func TestAuthenticate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		after  string
		cancel bool
		want   error
	}{
		{name: "success"},
		{name: "changed", after: "root:$mock$changed:", want: ErrUnauthorized},
		{name: "locked", after: "root:!:", want: ErrUnauthorized},
		{name: "canceled", cancel: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := testClient(t)
			calls := 0
			c.http.Transport = transport(func(*http.Request) (*http.Response, error) {
				calls++
				if tc.after != "" {
					if err := os.WriteFile(c.shadowPath, []byte(tc.after), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.cancel {
					cancel()
				}
				return rpcResponse(testLogin), nil
			})
			var want [32]byte
			if tc.want == nil {
				want = sha256.Sum256([]byte("$mock$hash"))
			}
			v, err := c.Authenticate(ctx, testPassword)
			if v != want || err != tc.want || calls != 1 {
				t.Fatalf("authenticate: %v, RPC calls: %d", err, calls)
			}
		})
	}
}
