package openwrt

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestHostsRevision(t *testing.T) {
	a, b := Host{"nas.lan", "192.168.1.10"}, Host{"printer.lan", "192.168.1.20"}
	if HostsRevision(nil) != HostsRevision([]Host{}) {
		t.Fatal("inconsistent empty list revision")
	}
	revision := HostsRevision([]Host{a, b})
	if !ValidHostsRevision(revision) || revision != HostsRevision([]Host{a, b}) {
		t.Fatal("invalid or unstable revision")
	}
	for _, changed := range [][]Host{{b, a}, {a}, {a, {b.Name, a.IP}}, {a, {"other.lan", b.IP}}} {
		if revision == HostsRevision(changed) {
			t.Fatalf("missed change to %+v", changed)
		}
	}
}

func TestNormalizeHosts(t *testing.T) {
	limit := strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("b", 61)
	entries := []Host{
		{"Router.LAN.", "0.0.0.0"},
		{"router.lan", "::"},
		{"123.4-b", "2001:0DB8::00A0"},
		{"A", "192.0.2.1"},
		{limit + ".", "::192.0.2.1"},
	}
	want := []Host{
		{"router.lan", "0.0.0.0"},
		{"router.lan", "::"},
		{"123.4-b", "2001:db8::a0"},
		{"a", "192.0.2.1"},
		{limit, "::c000:201"},
	}
	before := slices.Clone(entries)
	got, err := NormalizeHosts(entries)
	if err != nil || !slices.Equal(got, want) || !slices.Equal(entries, before) {
		t.Fatalf("normalization: %v, %v", got, err)
	}
	if got, err := NormalizeHosts([]Host{}); err != nil || got == nil || len(got) != 0 {
		t.Fatal("expected empty array")
	}
	full := make([]Host, 256)
	for i := range full {
		full[i] = Host{fmt.Sprintf("host%d", i), "::"}
	}
	if _, err := NormalizeHosts(full); err != nil {
		t.Fatal(err)
	}
	if _, err := NormalizeHosts(append(full, Host{"extra", "::"})); err != ErrInvalidHosts {
		t.Fatal("expected record limit")
	}
}

func TestRejectInvalidHosts(t *testing.T) {
	reject := func(rows ...Host) {
		t.Helper()
		if got, err := NormalizeHosts(rows); err != ErrInvalidHosts || got != nil {
			t.Fatalf("invalid entries accepted: %+v", rows)
		}
	}
	reject(nil...)
	reject(Host{"same", "0.0.0.0"}, Host{"Same.", "192.168.1.1"})
	reject(Host{"SAME", "::1"}, Host{"same.", "::"})
	for _, name := range []string{
		"", ".", "a..", "a..b", ".lan", "-a", "a-.lan", "1", "a.0123", "192.0.2.1",
		" local", "a b", "a\n", "example.org:80", "example.org/path", "https://example.org",
		"*.local", "_srv", "路由器", "K", strings.Repeat("a", 64) + ".lan",
		strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("a", 62),
	} {
		reject(Host{name, "127.0.0.1"})
	}
	for _, ip := range []string{
		"", "localhost", " 1.1.1.1", "1.1.1.1\n", "192.168.001.1", "127.1", "256.0.0.1", "127.0.0.1:53",
		"0.0.0.0/0", "::/0", "fe80::1%eth0", "[::1]", "::ffff:127.0.0.1", "::ffff:c000:201",
	} {
		reject(Host{"router", ip})
	}
}
