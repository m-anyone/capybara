package traffic

import (
	"context"
	"errors"
	"time"

	"capybara/internal/openwrt"
)

type deviceReader interface {
	Source
	TrafficDevice(context.Context, string) (openwrt.Traffic, bool, error)
}

type deviceSample struct {
	done chan struct{}
	sample
	err error
}

func (h *History) live(ctx context.Context, src Source, mac string, fresh bool) (sample, error) {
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
	reader, ok := src.(deviceReader)
	if !ok {
		rows, err := src.TrafficDay(ctx, "")
		row, present := rows[mac]
		s := sample{at: now, row: row, present: present}
		return s, s.verifyCycle(ctx, src, err)
	}
	if fresh {
		// 重置基准必须来自本次操作, 直接采样再交给落盘校验.
		s := sample{at: now}
		err := s.readDevice(ctx, reader, mac)
		return s, err
	}
	return h.deviceSample(ctx, reader, now, mac)
}

func (s *sample) readDevice(ctx context.Context, reader deviceReader, mac string) error {
	var err error
	s.row, s.present, err = reader.TrafficDevice(ctx, mac)
	return s.verifyCycle(ctx, reader, err)
}

// 先核对运行配置和路由器时间, 再按设备合并同一采样周期 (2 秒) 内的读取.
// 限制暂存的设备数, 避免频繁切换时保留过多快照.
func (h *History) deviceSample(ctx context.Context, reader deviceReader, now time.Time, mac string) (sample, error) {
	for {
		if err := ctx.Err(); err != nil {
			return sample{}, err
		}
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return sample{}, context.Canceled
		}
		shared := h.current[mac]
		if shared != nil && shared.at.Unix()/2 == now.Unix()/2 && sameCycle(shared.at, now) {
			h.mu.Unlock()
			select {
			case <-ctx.Done():
				return sample{}, ctx.Err()
			case <-shared.done:
				// 首个请求提前离开时, 仍在等待的客户端可接手采样.
				if errors.Is(shared.err, context.Canceled) || errors.Is(shared.err, context.DeadlineExceeded) {
					continue
				}
				return sample{at: now, row: shared.row, present: shared.present}, shared.err
			}
		}
		if h.current == nil || shared == nil && len(h.current) >= 64 {
			h.current = make(map[string]*deviceSample)
		}
		h.touchLocked()
		current := &deviceSample{done: make(chan struct{}), sample: sample{at: now}}
		h.current[mac] = current
		h.mu.Unlock()

		// 在唤醒等待者前确认周期, 跨日读数与其他失败样本一起淘汰.
		current.err = current.readDevice(ctx, reader, mac)
		h.mu.Lock()
		if current.err != nil && h.current[mac] == current {
			delete(h.current, mac)
		}
		close(current.done)
		h.mu.Unlock()
		return current.sample, current.err
	}
}

func (h *History) forgetSample(mac string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.current, mac)
}
