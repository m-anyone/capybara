package openwrt

import (
	"errors"
	"io"
	"os/exec"
	"slices"
	"testing"
	"time"
)

func TestRouterClock(t *testing.T) {
	for _, input := range []string{"2026-12-21T00:04:00+0800", "2026-12-20T12:05:00-0330", "invalid"} {
		client := &Client{run: func(cmd *exec.Cmd) error {
			if !slices.Equal(cmd.Args, []string{"/bin/date", "+%Y-%m-%dT%H:%M:%S%z"}) {
				t.Fatalf("unexpected command: %v", cmd.Args)
			}
			_, err := io.WriteString(cmd.Stdout, input+"\n")
			return err
		}}
		got, err := client.LocalTime(t.Context())
		if input == "invalid" {
			if !errors.Is(err, errResponse) {
				t.Fatal(err)
			}
		} else if err != nil || got.Format("2006-01-02T15:04:05-0700") != input {
			t.Fatalf("incorrect local time: %s, %v", got.Format(time.RFC3339), err)
		}
	}
}

func TestRebootCommand(t *testing.T) {
	// 替身只检查参数, 所有命令均在进程内模拟.
	client := &Client{run: func(cmd *exec.Cmd) error {
		if !slices.Equal(cmd.Args, []string{"/bin/ubus", "call", "system", "reboot"}) {
			t.Fatal(cmd.Args)
		}
		return errUnavailable
	}}
	if err := client.Reboot(t.Context()); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
}
