// Package traffic 只读汇总 OpenWrt nlbwmon 的当前计数和每日归档.
package traffic

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"capybara/internal/openwrt"
)

var ErrNotDaily = errors.New("traffic: nlbwmon is not configured for daily accounting")

type Source interface {
	LocalTime(context.Context) (time.Time, error)
	TrafficDaily(context.Context) (bool, error)
	TrafficDays(context.Context) ([]string, error)
	TrafficDay(ctx context.Context, day string) (map[string]openwrt.Traffic, error)
}

type Report struct {
	MAC   string    `json:"mac"`
	Start time.Time `json:"start"`
	// 当天、近 3 天、近 7 天、近 30 天和全部保留周期, 单位为字节.
	Totals [5]openwrt.Traffic `json:"totals"`
}

// 一个路由器使用一个 History. 仅保留各设备的历史合计, 当前周期每次实时查询.
type History struct {
	once   sync.Once
	gate   chan struct{}
	stale  atomic.Bool
	cycle  string
	loaded time.Time
	totals map[string][5]openwrt.Traffic
}

// Invalidate 使下一次查询重新读取系统归档, 安装任务可在已有查询结束前返回.
func (h *History) Invalidate() {
	h.stale.Store(true)
}

func (h *History) Report(ctx context.Context, src Source, mac string) (Report, error) {
	daily, err := src.TrafficDaily(ctx)
	if err != nil {
		return Report{}, err
	}
	if !daily {
		return Report{}, ErrNotDaily
	}
	now, err := src.LocalTime(ctx)
	if err != nil {
		return Report{}, err
	}
	// nlbwmon 的 /1 以 UTC 零点换日, 归档名使用该时刻在路由器上的本地日期.
	start := now.UTC().Truncate(24 * time.Hour).In(now.Location())
	current, err := src.TrafficDay(ctx, "")
	if err != nil {
		return Report{}, err
	}
	totals, err := h.archived(ctx, src, start, mac)
	if err != nil {
		return Report{}, err
	}
	if err := addPeriod(&totals, 0, current[mac]); err != nil {
		return Report{}, err
	}
	return Report{MAC: mac, Start: start, Totals: totals}, nil
}

func (h *History) archived(ctx context.Context, src Source, start time.Time, mac string) ([5]openwrt.Traffic, error) {
	// 并发请求共享一次归档汇总, 等待中的请求可以随客户端断开而取消.
	h.once.Do(func() { h.gate = make(chan struct{}, 1) })
	select {
	case h.gate <- struct{}{}:
		defer func() { <-h.gate }()
	case <-ctx.Done():
		return [5]openwrt.Traffic{}, ctx.Err()
	}
	if h.stale.Swap(false) {
		h.cycle, h.totals = "", nil
	}
	// 键包含时区偏移. 周期内定时刷新以跟随系统的归档轮换和清理.
	cycle := start.Format(time.RFC3339)
	if cycle != h.cycle || time.Since(h.loaded) >= 5*time.Minute {
		totals, err := readArchives(ctx, src, start)
		if err != nil {
			return [5]openwrt.Traffic{}, err
		}
		h.cycle, h.loaded, h.totals = cycle, time.Now(), totals
	}
	return h.totals[mac], nil
}

func readArchives(ctx context.Context, src Source, start time.Time) (map[string][5]openwrt.Traffic, error) {
	days, err := src.TrafficDays(ctx)
	if err != nil {
		return nil, err
	}
	// 按归档文件名计算日历日期差, 跨夏令时切换时每天仍按一个周期处理.
	today := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	totals := make(map[string][5]openwrt.Traffic)
	seen := make(map[string]bool)
	for _, day := range days {
		date, err := time.Parse(time.DateOnly, day)
		if err != nil || !date.Before(today) || seen[day] {
			continue
		}
		seen[day] = true
		rows, err := src.TrafficDay(ctx, day)
		if err != nil {
			return nil, err
		}
		age := int(today.Sub(date) / (24 * time.Hour))
		for mac, row := range rows {
			sum := totals[mac]
			if err := addPeriod(&sum, age, row); err != nil {
				return nil, err
			}
			totals[mac] = sum
		}
	}
	return totals, nil
}

func addPeriod(totals *[5]openwrt.Traffic, age int, row openwrt.Traffic) error {
	all := totals[len(totals)-1]
	if row.Upload > math.MaxUint64-all.Upload || row.Download > math.MaxUint64-all.Download {
		return errors.New("traffic: byte count overflow")
	}
	for i, days := range [...]int{1, 3, 7, 30, 0} {
		if days == 0 || age < days {
			totals[i].Upload += row.Upload
			totals[i].Download += row.Download
		}
	}
	return nil
}
