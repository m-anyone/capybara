package openwrt

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// 使用 OpenWrt 的本地时间和 UTC 偏移, 包括 /etc/TZ 设置的 POSIX 时区.
func (c *Client) LocalTime(ctx context.Context) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/date", "+%Y-%m-%dT%H:%M:%S%z")
	var buf statusBuffer
	cmd.Stdout = &buf
	if err := c.run(cmd); err != nil {
		return time.Time{}, errUnavailable
	}
	local, err := time.Parse("2006-01-02T15:04:05-0700", strings.TrimSpace(string(buf)))
	if err != nil {
		return time.Time{}, errResponse
	}
	return local, nil
}

// 计划到期后通过 OpenWrt 的固定系统接口请求正常重启.
func (c *Client) Reboot(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.run(exec.CommandContext(ctx, "/bin/ubus", "call", "system", "reboot"))
}
