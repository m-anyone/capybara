package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestWiFiRevisionChannel(t *testing.T) {
	c := testClient(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var closed *os.File
	c.run = func(cmd *exec.Cmd) error {
		closed = cmd.ExtraFiles[0]
		return os.ErrNotExist
	}
	if _, err := c.WiFi(ctx); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	if _, err := closed.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("channel after command failure: %v", err)
	}
	c.run = func(cmd *exec.Cmd) error {
		child := cmd.ExtraFiles[0]
		revision := func(input string) string {
			t.Helper()
			if _, err := child.WriteString(input + "\n"); err != nil {
				t.Fatal(err)
			}
			var version [32]byte
			if _, err := io.ReadFull(child, version[:]); err != nil || !ValidRevision(string(version[:])) {
				t.Fatal("invalid revision", err)
			}
			return string(version[:])
		}
		group := strings.Repeat("example", 2048)
		first := revision(group)
		if revision(group+"other") == first || revision(group) != first {
			t.Fatal("revision mismatch")
		}
		cancel()
		if _, err := child.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatalf("channel after cancellation: %v", err)
		}
		return ctx.Err()
	}
	if _, err := c.WiFi(ctx); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
}

func TestWiFiRevisionBound(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	if err := peer.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	go signWiFiRevisions(local)
	if _, err := io.WriteString(peer, strings.Repeat("x", maxResponse)); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Read(make([]byte, 32)); !errors.Is(err, io.EOF) {
		t.Fatalf("incomplete snapshot: %v", err)
	}
}

// 保持名称和双频分组不变, 只改无线密钥. 早先的版本在任何写入前都必须被拒绝.
func TestWiFiRevisionUCI(t *testing.T) {
	ctx := t.Context()
	c := isolatedWireless(t, strings.Replace(radioConfig, "option disabled '1'", "", 1), func() error { return nil })
	read := func() (WiFiRef, WiFiRef) {
		t.Helper()
		cfg, err := c.WiFi(ctx)
		if err != nil || len(cfg.Networks) != 2 {
			t.Fatal("unexpected networks", err)
		}
		data, err := json.Marshal(cfg)
		if err != nil || strings.Contains(string(data), "test-secret") || strings.Contains(string(data), "new-example") {
			t.Fatal("unexpected private field")
		}
		ref := func(n WiFiNetwork) WiFiRef {
			if !ValidRevision(n.Revision) {
				t.Fatal("invalid revision")
			}
			r := testWiFiRef(n)
			r.Revision = n.Revision
			return r
		}
		return ref(cfg.Networks[0]), ref(cfg.Networks[1])
	}
	old, guest := read()
	if err := c.UpdateWiFi(ctx, old, WiFiUpdate{Password: "new-example"}); err != nil {
		t.Fatal(err)
	}
	current, other := read()
	if old.Revision == current.Revision || guest != other {
		t.Fatal("expected a new revision only on the edited network")
	}
	rejectStaleWiFi(t, c, func() error { return c.EditWiFi(ctx, old, old.SSID, "other-example") })
	rejectStaleWiFi(t, c, func() error { return c.SetWiFiEnabled(ctx, old, false) })
	rejectStaleWiFi(t, c, func() error { return c.SetWiFiAccess(ctx, old, false, nil, nil, nil) })
	rejectStaleWiFi(t, c, func() error { return c.DeleteWiFi(ctx, old) })
	if err := c.SetWiFiEnabled(ctx, guest, false); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWiFiEnabled(ctx, current, false); err != nil {
		t.Fatal(err)
	}
	rejectStaleWiFi(t, c, func() error { return c.DeleteWiFi(ctx, current) })
}

func TestWiFiRevisionAccessUCI(t *testing.T) {
	if _, err := exec.LookPath("ucode"); err != nil {
		t.Skip("requires OpenWrt ucode and uci")
	}
	ctx := t.Context()
	c, before := newPowerWiFiEdit(t)
	run := c.run
	c.run = func(cmd *exec.Cmd) error {
		if len(cmd.Args) == 3 && cmd.Args[2] == wifiReadCode {
			cmd.Args[2] = strings.ReplaceAll(wifiReadCode, `require("ubus").connect(null, 1)`, "null")
		}
		return run(cmd)
	}
	cfg, err := c.WiFi(ctx)
	if err != nil || len(cfg.Networks) != 1 || !ValidRevision(cfg.Networks[0].Revision) {
		t.Fatal("expected one managed network", err)
	}
	ref := testWiFiRef(cfg.Networks[0])
	ref.Revision = cfg.Networks[0].Revision
	// 只修改防火墙权限, 已打开的删除确认也应要求重新核对.
	if err := c.SetWiFiAccess(ctx, ref, false, nil, nil, &before); err != nil {
		t.Fatal(err)
	}
	rejectStaleWiFi(t, c, func() error { return c.DeleteWiFi(ctx, ref) })
}
