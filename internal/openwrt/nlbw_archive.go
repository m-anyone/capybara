package openwrt

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
)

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
	active, err := c.activeNLBW(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(active.Dir)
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
