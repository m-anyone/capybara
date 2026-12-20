package openwrt

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"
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

type TrafficFiles struct {
	Days      []string
	Managed   bool
	Missing   bool
	Available *uint64
}

// 日期和空间来自同一个已核对的运行目录. 挂载点暂时无法查询时仍可展示统计.
func (c *Client) TrafficFiles(ctx context.Context) (TrafficFiles, error) {
	active, err := c.activeNLBW(ctx)
	if err != nil {
		return TrafficFiles{}, err
	}
	files := TrafficFiles{Managed: active.Managed && managedTrafficDir(active.Dir)}
	var fs syscall.Statfs_t
	if syscall.Statfs(active.Dir, &fs) == nil && fs.Bsize > 0 {
		available := uint64(fs.Bavail) * uint64(fs.Bsize)
		files.Available = &available
	}
	files.Days, err = trafficDays(active.Dir)
	if errors.Is(err, os.ErrNotExist) {
		// 初装时首份明细可能尚未写入. 缺失的目录保留已有告警, 同时允许空历史.
		files.Missing, files.Days = true, []string{}
		return files, nil
	}
	if err != nil {
		return files, errUnavailable
	}
	return files, nil
}

// nlbw -c list 遇到缺失日期会提前停止. 读取配置目录的文件名可保留间断的历史.
// 归档内容仍由 nlbw 按日期解析, 日期从新到旧返回, 同一天只计一次.
func trafficDays(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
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
