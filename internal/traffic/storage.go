package traffic

import (
	"context"
	"log/slog"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

// 和在线更新采用相同的系统余量. 指针区分可用空间为零和无法读取容量.
const storageReserve = 4 << 20

type StorageWarning struct {
	OverdueDays   int     `json:"overdueDays,omitempty"`
	LowSpaceBytes *uint64 `json:"lowSpaceBytes,omitempty"`
}

type storageMonitor struct {
	warning *StorageWarning
	next    time.Time
}

// 当期已重置设备只需读取目录. 与常规历史查询共享检查结果和后台任务.
func (h *History) includeStorage(ctx context.Context, src Source, r *Report) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.touchLocked()
	r.Storage = h.storage.warning
	if h.done == nil && !time.Now().Before(h.storage.next) {
		h.startScanLocked(ctx, src, nil, r.Start)
	}
}

func (m *storageMonitor) update(ctx context.Context, files openwrt.TrafficFiles, queue []archiveDay, err error) {
	var prev, next StorageWarning
	if m.warning != nil {
		prev = *m.warning
	}
	m.next = time.Now().Add(refreshInterval)
	// 目录或容量读取失败时沿用上次对应的告警, 避免把查询故障当作恢复.
	if err != nil || files.Missing {
		m.next = time.Now().Add(retryInterval)
		next.OverdueDays = prev.OverdueDays
	} else if files.Managed {
		// 换日和 cron 的 03:15 并不同步. 给刚过期的明细留出一次完整的调度机会.
		// 在排除已提交指纹前计数, 覆盖 SQLite 已提交但原件清理失败的情形.
		for _, day := range queue {
			if day.age > retainedDays {
				next.OverdueDays++
			}
		}
	}
	if files.Available == nil {
		next.LowSpaceBytes = prev.LowSpaceBytes
	} else if *files.Available < storageReserve {
		next.LowSpaceBytes = files.Available
	}
	if next.OverdueDays > 0 && prev.OverdueDays == 0 {
		diagnostics.Warn(ctx, "traffic.backlog", "failed", diagnostics.Reason("archive_overdue"), slog.Int("count", next.OverdueDays))
	} else if next.OverdueDays == 0 && prev.OverdueDays > 0 {
		diagnostics.Info(ctx, "traffic.backlog", "recovered")
	}
	if next.LowSpaceBytes != nil && prev.LowSpaceBytes == nil {
		warnLowSpace(ctx, *next.LowSpaceBytes)
	} else if next.LowSpaceBytes == nil && prev.LowSpaceBytes != nil {
		diagnostics.Info(ctx, "traffic.space", "recovered")
	}
	m.warning = nil
	if next != (StorageWarning{}) {
		m.warning = &next
	}
}

func warnLowSpace(ctx context.Context, available uint64) {
	diagnostics.Warn(ctx, "traffic.space", "failed", diagnostics.Reason("archive_space"), slog.Int64("sizeBytes", int64(available)))
}
