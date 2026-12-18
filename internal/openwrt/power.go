package openwrt

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type BootInfo struct {
	ID      string
	Started time.Time
	Now     time.Time
}

var bootIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (c *Client) BootInfo(ctx context.Context) (BootInfo, error) {
	return c.bootInfo(ctx, os.DirFS("/proc"))
}

func (c *Client) bootInfo(ctx context.Context, proc fs.FS) (BootInfo, error) {
	raw, err := fs.ReadFile(proc, "sys/kernel/random/boot_id")
	if err != nil {
		return BootInfo{}, errUnavailable
	}
	id := strings.TrimSpace(string(raw))
	if !bootIDPattern.MatchString(id) {
		return BootInfo{}, errResponse
	}
	now, err := c.LocalTime(ctx)
	if err != nil {
		return BootInfo{}, err
	}
	started, err := bootEpoch(proc, now)
	if err != nil {
		return BootInfo{}, err
	}
	// 开机和当前时刻可能跨越夏令时边界, 让路由器按启动时刻计算当时的时区偏移.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/date", "-d", "@"+strconv.FormatInt(started, 10), "+%Y-%m-%dT%H:%M:%S%z")
	var buf statusBuffer
	cmd.Stdout = &buf
	if c.run(cmd) != nil {
		return BootInfo{}, errUnavailable
	}
	local, err := time.Parse("2006-01-02T15:04:05-0700", strings.TrimSpace(string(buf)))
	if err != nil || local.Unix() != started {
		return BootInfo{}, errResponse
	}
	return BootInfo{ID: id, Started: local, Now: now}, nil
}

// 校时后重新读取内核给出的启动秒数, 以 boot_id 识别同一次启动.
// 部分精简系统缺少 btime 字段时, 从运行时长回推.
func bootEpoch(proc fs.FS, now time.Time) (int64, error) {
	if raw, err := fs.ReadFile(proc, "stat"); err == nil {
		for line := range strings.SplitSeq(string(raw), "\n") {
			if text, ok := strings.CutPrefix(line, "btime "); ok {
				value, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
				if err == nil && value >= 0 && value <= now.Unix() {
					return value, nil
				}
				return 0, errResponse
			}
		}
	}
	raw, err := fs.ReadFile(proc, "uptime")
	if err != nil {
		return 0, errUnavailable
	}
	text, _, _ := strings.Cut(string(raw), " ")
	elapsed, err := time.ParseDuration(text + "s")
	if err != nil || elapsed < 0 || int64(elapsed/time.Second) > now.Unix() {
		return 0, errResponse
	}
	return now.Unix() - int64(elapsed/time.Second), nil
}
