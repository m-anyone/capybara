package server

import (
	"context"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const (
	deviceRetention     = 180 * 24 * time.Hour
	deviceCheckInterval = time.Minute
	deviceSaveInterval  = 15 * time.Minute
)

type observation struct {
	store.DeviceHistory
	saved int64
}

type deviceHistory struct {
	// 后台采样, 页面刷新和忘记设备从读取在线快照起串行, 防止旧请求重新插入已删除的历史.
	mu      sync.Mutex
	recent  map[string]observation
	edits   sync.RWMutex
	failure string
}

// StartDeviceHistory 在没有浏览器访问时继续采集. 正常停服和升级前保存最后一次在线快照.
func (a *api) StartDeviceHistory(parent context.Context) func() {
	ctx, cancel := context.WithCancel(a.logs.Context(parent))
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(deviceCheckInterval)
		defer ticker.Stop()
		// 先采集一次, 下一轮再清理, 给启动中的网络接口和系统校时留出时间.
		nextCleanup := time.Now().Add(deviceCheckInterval)
		for ctx.Err() == nil {
			now := time.Now()
			if !now.Before(nextCleanup) {
				if a.expireDevices(ctx) {
					nextCleanup = now.Add(24 * time.Hour)
				}
			} else {
				a.sampleDevices(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() {
		cancel()
		<-done
		flush, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		a.history.mu.Lock()
		defer a.history.mu.Unlock()
		// 空快照会提交所有仍在内存中的观测值, 时间沿用实际采集时间.
		a.history.observe(flush, a.db, nil, time.Now())
	}
}

func (a *api) sampleDevices(ctx context.Context) {
	h := &a.history
	h.mu.Lock()
	defer h.mu.Unlock()
	rows, err := a.router.Devices(ctx)
	if err != nil {
		h.report(ctx, "unavailable")
		return
	}
	h.observe(ctx, a.db, rows, time.Now())
}

// 合并连续在线期间的写入, 设备首次出现和离开时立即保存. 仅保留当前在线或等待写入的记录.
func (h *deviceHistory) observe(ctx context.Context, db *store.Store, rows []openwrt.Device, now time.Time) error {
	live := make(map[string]observation, len(rows))
	for _, d := range rows {
		prev := h.recent[d.MAC]
		row := store.DeviceHistory{
			MAC: d.MAC, Hostname: d.AutoHostname(), Addresses: d.Addresses,
			Connection: d.Connection, Interface: d.Interface, SSID: d.SSID, Band: d.Band, LastSeen: now.Unix(),
		}
		// 关联和地址分配可能出现在不同轮次, 沿用最近一次识别到的自动名称和地址.
		if row.Hostname == "" {
			row.Hostname = prev.Hostname
		}
		if len(row.Addresses) == 0 {
			row.Addresses = prev.Addresses
		}
		// 临近离线时可达邻居有时只剩网桥名称. 历史沿用最近一次确认的接入方式.
		if row.Connection == "unknown" && prev.Connection != "" {
			row.Connection, row.Interface, row.SSID, row.Band = prev.Connection, prev.Interface, prev.SSID, prev.Band
		}
		if row.Connection == "wifi" && row.SSID == "" && row.Interface == prev.Interface {
			row.SSID = prev.SSID
		}
		live[d.MAC] = observation{row, prev.saved}
	}

	var batch []store.DeviceHistory
	for mac, seen := range live {
		if seen.saved == 0 || seen.LastSeen-seen.saved >= int64(deviceSaveInterval/time.Second) {
			batch = append(batch, seen.DeviceHistory)
			seen.saved = seen.LastSeen
			live[mac] = seen
		}
	}
	for mac, seen := range h.recent {
		if _, ok := live[mac]; !ok && seen.LastSeen > seen.saved {
			batch = append(batch, seen.DeviceHistory)
		}
	}
	if err := db.RecordDeviceHistory(ctx, batch); err != nil {
		// 保留尚未落盘的观测值, 下一次采样重试, 包括已经离线的设备.
		for _, row := range batch {
			live[row.MAC] = observation{DeviceHistory: row}
		}
		h.recent = live
		h.report(ctx, "database")
		return err
	}
	h.recent = live
	h.report(ctx, "")
	return nil
}

func (h *deviceHistory) report(ctx context.Context, reason string) {
	if ctx.Err() != nil || reason == h.failure {
		return
	}
	h.failure = reason
	if reason != "" {
		diagnostics.Warn(ctx, "devices.history", "retry", diagnostics.Reason(reason))
	} else {
		diagnostics.Info(ctx, "devices.history", "recovered")
	}
}
