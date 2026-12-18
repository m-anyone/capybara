package openwrt

import (
	"errors"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"testing/fstest"
	"time"
)

const testBootID = "edd10bea-baea-46f3-b87c-a980c05a410c"

func TestBootInfoLocalOffsets(t *testing.T) {
	// 夏令时结束时有两个当地 01:30, 启动和当前时间需各用对应的偏移.
	start := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).Unix()
	proc := fstest.MapFS{
		"sys/kernel/random/boot_id": {Data: []byte(testBootID + "\n")},
		"stat":                      {Data: []byte("cpu 0 0 0 0\nbtime " + strconv.FormatInt(start, 10) + "\n")},
	}
	for _, source := range []string{"stat", "uptime"} {
		t.Run(source, func(t *testing.T) {
			if source == "uptime" {
				proc["stat"] = &fstest.MapFile{Data: []byte("cpu 0 0 0 0\n")}
				proc["uptime"] = &fstest.MapFile{Data: []byte("3600.35 4567.89\n")}
			}
			c := testClient(t)
			c.run = func(cmd *exec.Cmd) error {
				if cmd.Path != "/bin/date" {
					t.Fatal("unexpected command")
				}
				var result string
				switch {
				case slices.Equal(cmd.Args[1:], []string{"+%Y-%m-%dT%H:%M:%S%z"}):
					result = "2026-10-25T01:30:00+0000"
				case slices.Equal(cmd.Args[1:], []string{"-d", "@" + strconv.FormatInt(start, 10), "+%Y-%m-%dT%H:%M:%S%z"}):
					result = "2026-10-25T01:30:00+0100"
				default:
					t.Fatalf("unexpected arguments: %v", cmd.Args)
				}
				_, err := io.WriteString(cmd.Stdout, result+"\n")
				return err
			}
			info, err := c.bootInfo(t.Context(), proc)
			if err != nil || info.ID != testBootID || info.Started.Format(time.RFC3339) != "2026-10-25T01:30:00+01:00" || info.Now.Sub(info.Started) != time.Hour {
				t.Fatalf("boot info: %+v, %v", info, err)
			}
		})
	}
}

func TestBootInfoInvalid(t *testing.T) {
	c := testClient(t)
	c.run = func(cmd *exec.Cmd) error {
		_, err := io.WriteString(cmd.Stdout, "2026-10-25T01:30:00+0000")
		return err
	}
	proc := fstest.MapFS{}
	check := func(want error) {
		t.Helper()
		if _, err := c.bootInfo(t.Context(), proc); !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	check(errUnavailable)
	proc["sys/kernel/random/boot_id"] = &fstest.MapFile{Data: []byte("invalid")}
	check(errResponse)
	proc["sys/kernel/random/boot_id"] = &fstest.MapFile{Data: []byte(testBootID)}
	check(errUnavailable)
	proc["uptime"] = &fstest.MapFile{Data: []byte("-3.2 0.0")}
	check(errResponse)
	proc["stat"] = &fstest.MapFile{Data: []byte("btime 9999999999\n")}
	check(errResponse)
	proc["stat"] = &fstest.MapFile{Data: []byte("btime 1700000000\n")}
	check(errResponse) // date 返回值与请求的启动时间不同.
}
