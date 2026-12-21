package openwrt

import (
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"
)

const (
	blockMAC   = "02:00:00:00:00:ab"
	blockOther = "02:00:00:00:00:cd"
	blockNote  = `客厅 #1: 家人的 '小屏' "电视" \ 😃`
)

func TestDeviceBlockValidation(t *testing.T) {
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error { t.Fatal("unexpected command"); return nil }
	for _, mac := range []string{"", "01:00:00:00:00:01", "00:00:00:00:00:00", "02:ff:ff:ff:ff:ff\n"} {
		if _, err := c.SetDeviceBlocked(t.Context(), DeviceBlock{MAC: mac}, false, true); err != ErrInvalidWiFi {
			t.Fatal(mac, err)
		}
	}
	for _, note := range []string{"\n", "test\x00", string([]byte{255}), strings.Repeat("屏", 65)} {
		if _, err := c.SetDeviceBlocked(t.Context(), DeviceBlock{MAC: blockMAC, Note: note}, false, true); err != ErrInvalidWiFi {
			t.Fatal("accepted invalid note", err)
		}
	}
	if _, err := c.SetDeviceBlocked(t.Context(), DeviceBlock{MAC: blockMAC}, true, true); err != ErrInvalidWiFi {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.SetDeviceBlocked(ctx, DeviceBlock{MAC: blockMAC}, true, false); err != context.Canceled {
		t.Fatal(err)
	}
	for _, reply := range []string{`[{}]`, `[{"mac":"ff:ff:ff:ff:ff:ff"}]`, `[{"mac":"02:00:00:00:00:ab","note":"\n"}]`,
		`[{"mac":"02:00:00:00:00:ab"},{"mac":"02:00:00:00:00:ab"}]`, `{}`} {
		c.run = func(cmd *exec.Cmd) error { _, err := io.WriteString(cmd.Stdout, reply); return err }
		if _, err := c.DeviceBlocks(t.Context()); err != errResponse {
			t.Fatal(reply, err)
		}
	}
}
