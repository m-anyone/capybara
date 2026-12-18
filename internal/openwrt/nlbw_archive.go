package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// 先检查程序及计费周期. 切换到按日统计也会启动服务, 可以一次完成配置.
func (c *Client) TrafficDaily(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	err := c.nlbwExecutable(nlbwPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, ErrNLBWMissing
	}
	if err != nil {
		return false, errUnavailable
	}
	// 单个数字是每月开始计费的日期. 固定起点加 /1 才表示每日归档.
	out, err := c.readNLBW(ctx, "/sbin/uci", "-q", "get", "nlbwmon.@nlbwmon[0].database_interval")
	if err != nil || !dailyInterval(string(out)) {
		return false, err
	}
	if err := c.nlbwSocketStatus(); err != nil {
		return false, err
	}
	return true, nil
}

func (c *Client) nlbwSocketStatus() error {
	socket, err := c.stat(nlbwSocket)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNLBWStopped
	}
	if err != nil || socket.Mode().Type() != os.ModeSocket {
		return errUnavailable
	}
	return nil
}

func dailyInterval(raw string) bool {
	start, interval, _ := strings.Cut(strings.TrimSpace(raw), "/")
	date, err := time.Parse(time.DateOnly, start)
	// 与 nlbwmon 的 interval_pton 保持相同的起始年份范围.
	return err == nil && date.Year() >= 2000 && date.Year() <= 3000 && interval == "1"
}

// nlbw -c list 遇到缺失日期会提前停止. 读取配置目录的文件名可保留间断的历史.
// 归档内容仍由 nlbw 按日期解析, 日期从新到旧返回, 同一天只计一次.
func (c *Client) TrafficDays(ctx context.Context) ([]string, error) {
	out, err := c.readNLBW(ctx, "/sbin/uci", "-q", "get", "nlbwmon.@nlbwmon[0].database_directory")
	if err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		dir = "/var/lib/nlbwmon"
	}
	dir = strings.TrimRight(dir, "/")
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.ContainsAny(dir, "\x00\r\n") {
		return nil, errResponse
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errUnavailable
	}
	days := make([]string, 0, len(entries))
	// ReadDir 按名称排序, YYYYMMDD 的字典序与时间顺序一致.
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name, suffix, _ := strings.Cut(entry.Name(), ".")
		if suffix != "db" && suffix != "db.gz" {
			continue
		}
		if t, err := time.Parse("20060102", name); err == nil {
			days = append(days, t.Format(time.DateOnly))
		}
	}
	slices.Reverse(days)
	return slices.Compact(days), nil
}
