package traffic

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const (
	refreshInterval = 5 * time.Minute
	retryInterval   = 30 * time.Second
	batchSize       = 64
)

// 采样请求只读取缓存. 所有设备共用一个归档任务, 耗时的系统查询始终在锁外完成.
func (h *History) includeHistory(ctx context.Context, src Source, r *Report, maxAge int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	cycle := r.Start.Format(time.RFC3339)
	a := h.cache
	if a == nil || a.cycle != cycle || (h.done == nil && !a.expires.IsZero() && !now.Before(a.expires)) {
		if h.cancel != nil {
			h.cancel()
		}
		a = &archives{cycle: cycle, totals: make(map[string]*[5]total)}
		h.cache = a
	}
	if !h.closed && h.done == nil && !now.Before(a.nextTry) {
		// 正常归档已计入汇总, 重试只补读失败的日期, 每个日期最多计入一次.
		if len(a.queue) == 0 && len(a.failed) > 0 {
			a.queue, a.failed, a.retrying = a.failed, nil, true
		}
		job, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		h.done, h.cancel = make(chan struct{}), cancel
		go h.scan(job, src, a, r.Start)
	}
	a.fill(r, maxAge)
}

func (h *History) scan(ctx context.Context, src Source, a *archives, start time.Time) {
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.cancel()
		close(h.done)
		h.cancel, h.done = nil, nil
	}()
	if !a.listed {
		days, err := src.TrafficDays(ctx)
		if h.discardMismatchedCache(err) {
			return
		}
		var resets map[string]store.TrafficReset
		if err == nil && h.Resets != nil {
			resets, err = h.Resets.TrafficResets(ctx)
		}
		queue := orderedDays(start, days)
		// 先列文件, 再在同一个 SQLite 快照中读取累计值和完成日期. 已提交但
		// 上次未及清理的文件只使用 SQLite 结果, 防止断电后的重复统计.
		var saved store.TrafficArchive
		var archiveErr error
		if err == nil && h.Resets != nil {
			saved, archiveErr = h.Resets.TrafficArchive(ctx)
			queue = slices.DeleteFunc(queue, func(day archiveDay) bool {
				_, done := saved.Days[day.name]
				return done || (archiveErr != nil && day.age >= retainedDays)
			})
		}
		h.mu.Lock()
		if h.cache != a || h.closed {
			h.mu.Unlock()
			return
		}
		if err != nil {
			a.listFailed, a.nextTry = true, time.Now().Add(retryInterval)
			h.mu.Unlock()
			h.logResult(ctx, "archive_list", 0)
			return
		}
		a.listed, a.listFailed, a.resets, a.queue = true, false, resets, queue
		a.archived, a.archiveCount, a.archiveFailed = saved.Totals, len(saved.Days), archiveErr != nil
		h.mu.Unlock()
	}

	// 限定一次后台任务的时间和读取量. 大量归档由后续轮询接续, 页面关闭后停止追加工作.
	for range batchSize {
		if len(a.queue) == 0 || ctx.Err() != nil {
			break
		}
		day := a.queue[0]
		rows, err := src.TrafficDay(ctx, day.name)
		if h.discardMismatchedCache(err) {
			return
		}
		// 最后一个待汇总的过期文件可能在扫描期间被 cron 移入 SQLite.
		// 发布累计值前核对进度, 有新提交时用下一次轮询重新建立一致的快照.
		var checkErr error
		if h.Resets != nil && day.age >= retainedDays && len(a.queue) == 1 {
			var latest store.TrafficArchive
			latest, checkErr = h.Resets.TrafficArchive(ctx)
			if checkErr == nil && len(latest.Days) != a.archiveCount {
				h.mu.Lock()
				if h.cache == a {
					h.cache = nil
				}
				h.mu.Unlock()
				return
			}
		}
		h.mu.Lock()
		if h.cache != a || h.closed {
			h.mu.Unlock()
			return
		}
		a.queue = a.queue[1:]
		a.archiveFailed = a.archiveFailed || checkErr != nil
		if err != nil {
			a.failed = append(a.failed, day)
		} else {
			a.merge(start, day.age, rows)
		}
		h.mu.Unlock()
	}
	h.mu.Lock()
	if h.cache != a || h.closed {
		h.mu.Unlock()
		return
	}
	if len(a.queue) == 0 {
		if !a.retrying {
			a.expires = time.Now().Add(refreshInterval)
		}
		if a.archiveFailed {
			a.expires = time.Now().Add(retryInterval)
		}
		a.retrying = false
		a.nextTry = a.expires
		if len(a.failed) > 0 {
			a.nextTry = time.Now().Add(retryInterval)
		}
	}
	h.mu.Unlock()
	if a.archiveFailed {
		h.logResult(ctx, "database", 0)
	} else if len(a.failed) > 0 {
		h.logResult(ctx, "archive_day", len(a.failed))
	} else if len(a.queue) == 0 {
		h.logResult(ctx, "", 0)
	}
}

// 归档任务串行执行. 只记录失败类型的变化和恢复, 保留触发查询的请求编号.
func (h *History) logResult(ctx context.Context, reason string, count int) {
	if reason == h.fault {
		return
	}
	h.fault = reason
	if reason == "" {
		diagnostics.Info(ctx, "traffic.archive", "recovered")
	} else {
		diagnostics.Warn(ctx, "traffic.archive", "failed", diagnostics.Reason(reason), slog.Int("count", count))
	}
}

// 运行参数变化会影响整份缓存. 即使服务由外部修复, 也要从新的统计目录重新汇总.
func (h *History) discardMismatchedCache(err error) bool {
	if !errors.Is(err, openwrt.ErrNLBWMismatch) {
		return false
	}
	h.Invalidate()
	return true
}

func (h *History) Invalidate() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cache = nil
	if h.cancel != nil {
		h.cancel()
	}
}

// 关闭服务或在线更新时回收最后一个后台查询, 防止旧进程继续访问 nlbwmon.
func (h *History) Stop() {
	h.mu.Lock()
	h.closed = true
	done := h.done
	if h.cancel != nil {
		h.cancel()
	}
	h.mu.Unlock()
	if done != nil {
		<-done
	}
}
