// Package traffic 汇总 nlbwmon 的当前计数和每日明细, 并按设备归档过期流量.
package traffic

import (
	"context"
	"errors"
	"sync"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

var (
	ErrNotDaily        = errors.New("traffic: nlbwmon is not configured for daily accounting")
	ErrResetStorage    = errors.New("traffic: could not save reset")
	ErrResetCheckpoint = errors.New("traffic: could not confirm saved device counters")
)

type Source interface {
	LocalTime(context.Context) (time.Time, error)
	TrafficDaily(context.Context) (bool, error)
	TrafficDays(context.Context) ([]string, error)
	TrafficDay(ctx context.Context, day string) (map[string]openwrt.Traffic, error)
	CommitTraffic(ctx context.Context, day, mac string, baseline openwrt.Traffic) error
}

type ResetStore interface {
	TrafficArchive(context.Context) (store.TrafficArchive, error)
	CompareAndSwapTrafficReset(context.Context, string, store.TrafficReset, store.TrafficReset) (bool, error)
	TrafficReset(context.Context, string) (store.TrafficReset, error)
	TrafficResets(context.Context) (map[string]store.TrafficReset, error)
	SetTrafficReset(context.Context, string, store.TrafficReset) error
}

type Report struct {
	MAC     string     `json:"mac"`
	Start   time.Time  `json:"start"`
	ResetAt *time.Time `json:"resetAt,omitempty"`
	// 当天、近 3 天、近 7 天、近 30 天和累计. 仅 ready 对应的字节数可展示.
	Totals [5]openwrt.Traffic `json:"totals"`
	States [5]string          `json:"states"`
}

type History struct {
	Resets ResetStore
	// 仅完成上次确认过的待重置请求时申请系统写锁. 普通采样保持独立.
	BeginResetRecovery func() func()
	resetMu            sync.Mutex

	mu     sync.Mutex
	cache  *archives
	done   chan struct{}
	cancel context.CancelFunc
	closed bool
	fault  string
}

type sample struct {
	at      time.Time
	row     openwrt.Traffic
	present bool
}

func live(ctx context.Context, src Source, mac string) (sample, error) {
	daily, err := src.TrafficDaily(ctx)
	if err != nil {
		return sample{}, err
	}
	if !daily {
		return sample{}, ErrNotDaily
	}
	now, err := src.LocalTime(ctx)
	if err != nil {
		return sample{}, err
	}
	rows, err := src.TrafficDay(ctx, "")
	row, present := rows[mac]
	return sample{at: now, row: row, present: present}, err
}

func (s sample) baseline() store.TrafficReset {
	return store.TrafficReset{
		At: s.at.Unix(), Day: cycleStart(s.at).Format(time.DateOnly),
		Upload: s.row.Upload, Download: s.row.Download,
	}
}

// 每日归档由所有设备共用. 单设备重置清除该设备的长期累计, 以系统读数为增量起点.
// 当天数据格式损坏时先记下用户的重置意图, 以恢复后的第一份有效样本为起点.
func (h *History) Reset(ctx context.Context, src Source, mac string) (pending bool, err error) {
	h.resetMu.Lock()
	defer h.resetMu.Unlock()
	if h.Resets == nil {
		return false, ErrResetStorage
	}
	s, err := live(ctx, src, mac)
	pending = errors.Is(err, openwrt.ErrInvalidTrafficSample) && !s.at.IsZero()
	if err != nil && !pending {
		return false, err
	}
	reset := s.baseline()
	reset.Pending = pending
	if pending {
		reset.Upload, reset.Download = 0, 0
	} else if !s.checkpoint(ctx, src, mac) {
		return false, ErrResetCheckpoint
	}
	if h.Resets.SetTrafficReset(ctx, mac, reset) != nil {
		return false, ErrResetStorage
	}
	return pending, nil
}

// 仅在待重置或计数器回退时修正基准. 用旧值核对, 避免迟到的读取覆盖新的重置操作.
func (h *History) reconcile(ctx context.Context, mac string, s sample, old store.TrafficReset) (store.TrafficReset, error) {
	next := old
	if old.Pending {
		next = s.baseline()
	} else if s.present {
		next.Upload = min(old.Upload, s.row.Upload)
		next.Download = min(old.Download, s.row.Download)
	}
	if next == old {
		return old, nil
	}
	ok, err := h.Resets.CompareAndSwapTrafficReset(ctx, mac, old, next)
	if err != nil {
		return old, ErrResetStorage
	}
	if !ok {
		return h.Resets.TrafficReset(ctx, mac)
	}
	return next, nil
}

func (h *History) Report(ctx context.Context, src Source, mac string) (Report, error) {
	var reset store.TrafficReset
	var err error
	if h.Resets != nil {
		reset, err = h.Resets.TrafficReset(ctx, mac)
		if err != nil {
			return Report{}, err
		}
	}
	if reset.Pending {
		// 并发查询只让第一份有效样本触发落盘. 等待期间其它请求可能已完成重置.
		h.resetMu.Lock()
		defer h.resetMu.Unlock()
		reset, err = h.Resets.TrafficReset(ctx, mac)
		if err != nil {
			return Report{}, ErrResetStorage
		}
		if reset.Pending && h.BeginResetRecovery != nil {
			finish := h.BeginResetRecovery()
			if finish == nil {
				return Report{}, ErrResetCheckpoint
			}
			defer finish()
		}
	}
	s, err := live(ctx, src, mac)
	if err != nil {
		return Report{}, err
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	// nlbwmon 的 /1 以 UTC 零点换日, 归档名使用该时刻在路由器上的本地日期.
	start := cycleStart(s.at)
	r := Report{MAC: mac, Start: start}
	if reset.At != 0 {
		if reset.Pending && !s.checkpoint(ctx, src, mac) {
			return Report{}, ErrResetCheckpoint
		}
		if reset.Pending || reset.At >= start.Unix() {
			reset, err = h.reconcile(ctx, mac, s, reset)
			if err != nil || reset.Pending {
				return Report{}, ErrResetStorage
			}
		}
		at := time.Unix(reset.At, 0).In(s.at.Location())
		r.ResetAt = &at
		if !at.Before(start) {
			// 重置当期的全部统计仅取本期增量. 旧归档即使完全无法访问也可直接返回.
			increment := delta(s.row, reset)
			for i := range r.Totals {
				r.Totals[i], r.States[i] = increment, ready
			}
			return r, nil
		}
	}
	r.Totals[0], r.States[0] = s.row, ready
	h.includeHistory(ctx, src, &r, resetAge(start, reset))
	return r, nil
}
