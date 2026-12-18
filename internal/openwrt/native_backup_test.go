package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func nativeClient(t *testing.T, output string, args ...string) *Client {
	t.Helper()
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path != args[0] || !slices.Equal(cmd.Args, args) || cmd.Stdin != nil || cmd.Stderr != nil {
			t.Fatal("unexpected backup command")
		}
		_, err := io.WriteString(cmd.Stdout, output)
		return err
	}
	return c
}

func TestNativeBackupPipes(t *testing.T) {
	// 模拟含 NUL、非 UTF-8 及换行的二进制归档, 验证参数和字节均完整保留.
	raw := []byte{0x1f, 0x8b, 0x08, 0x00, 0xff, 0x0a, 0xd0, 0x00}
	c := nativeClient(t, string(raw), "/sbin/sysupgrade", "-b", "-")
	archive, err := c.BackupOpenWrt(t.Context())
	if err != nil || !bytes.Equal(archive, raw) {
		t.Fatalf("backup: %v", err)
	}
	calls := 0
	c.run = func(cmd *exec.Cmd) error {
		calls++
		if cmd.Path != "/sbin/sysupgrade" || !slices.Equal(cmd.Args, []string{"/sbin/sysupgrade", "-r", "-"}) || cmd.Stdout != nil || cmd.Stderr != nil || cmd.Stdin == nil {
			t.Fatal("unexpected restore command")
		}
		body, err := io.ReadAll(cmd.Stdin)
		if err != nil || !bytes.Equal(body, raw) {
			t.Fatal("restore payload mismatch")
		}
		return nil
	}
	if err := c.RestoreOpenWrt(t.Context(), archive); err != nil || calls != 1 {
		t.Fatalf("restore calls=%d, %v", calls, err)
	}
}

func TestNativeBackupLimits(t *testing.T) {
	c := testClient(t)
	payload := make([]byte, MaxNativeBackupBytes+1)
	for _, bad := range [][]byte{nil, {}, payload} {
		if err := c.RestoreOpenWrt(t.Context(), bad); err != errResponse {
			t.Fatalf("restore limit: %v", err)
		}
	}
	for _, size := range []int{0, MaxNativeBackupBytes, MaxNativeBackupBytes + 1} {
		c.run = func(cmd *exec.Cmd) error {
			if size > 0 {
				if _, err := cmd.Stdout.Write(payload[:1]); err != nil {
					return err
				}
				_, _ = cmd.Stdout.Write(payload[1:size])
			}
			return nil
		}
		got, err := c.BackupOpenWrt(t.Context())
		if size == MaxNativeBackupBytes {
			if err != nil || len(got) != size {
				t.Fatalf("exact limit: %d,%v", len(got), err)
			}
		} else if !errors.Is(err, errResponse) || got != nil {
			t.Fatalf("invalid output: size=%d, %v", len(got), err)
		}
	}
}

func TestBackupFiles(t *testing.T) {
	files := func(text string) ([]string, error) {
		return nativeClient(t, text, "/sbin/sysupgrade", "-l").BackupFiles(t.Context())
	}
	got, err := files("/etc/config/system\n/etc/config/with space\r\n/etc/shadow")
	if err != nil || !slices.Equal(got, []string{"/etc/config/system", "/etc/config/with space", "/etc/shadow"}) {
		t.Fatalf("files: %v, %v", got, err)
	}
	for _, bad := range []string{"", "/", "etc/config/system", "/etc/config/system\n/../tmp/a", "/etc//shadow", "/etc/a\x00b", "/etc/\xff", strings.Repeat("/", maxResponse+1)} {
		if got, err := files(bad); err != errResponse || got != nil {
			t.Fatalf("invalid file list: %v", err)
		}
	}
}

func TestFirmwareIdentity(t *testing.T) {
	identity := func(output string) (FirmwareIdentity, error) {
		return nativeClient(t, output, "/bin/ubus", "call", "system", "board").FirmwareIdentity(t.Context())
	}
	board := `{"hostname":"private","board_name":"glinet,gl-mt6000","model":"GL.iNet GL-MT6000","release":{"target":"mediatek/filogic","version":"25.12.6","description":"other"}}`
	got, err := identity(board)
	data, marshalErr := json.Marshal(got)
	if err != nil || marshalErr != nil || string(data) != `{"board":"glinet,gl-mt6000","model":"GL.iNet GL-MT6000","target":"mediatek/filogic","version":"25.12.6"}` {
		t.Fatalf("identity: %+v, %v", got, err)
	}
	for _, bad := range []string{"bad json", "{}", strings.Replace(board, "board_name", "other", 1), strings.Replace(board, "25.12.6", `a\nb`, 1)} {
		if got, err := identity(bad); err != errResponse || got != (FirmwareIdentity{}) {
			t.Fatalf("invalid identity: %+v,%v", got, err)
		}
	}
}

func TestNativeCommandsErrors(t *testing.T) {
	c := testClient(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.RestoreOpenWrt(ctx, []byte("data")); err != context.Canceled {
		t.Fatalf("cancelled: %v", err)
	}
	c.run = func(*exec.Cmd) error { return errors.New("private command output") }
	if data, err := c.BackupOpenWrt(t.Context()); err != errUnavailable || data != nil {
		t.Fatalf("backup: %v", err)
	}
	if err := c.RestoreOpenWrt(t.Context(), []byte("data")); err != errUnavailable {
		t.Fatalf("restore: %v", err)
	}
	if _, err := c.FirmwareIdentity(t.Context()); err != errUnavailable {
		t.Fatalf("board: %v", err)
	}
	synctest.Test(t, func(t *testing.T) {
		c.run = func(*exec.Cmd) error { time.Sleep(11 * time.Second); return errors.New("private command output") }
		if _, err := c.BackupFiles(t.Context()); err != context.DeadlineExceeded {
			t.Fatalf("timeout: %v", err)
		}
	})
}
