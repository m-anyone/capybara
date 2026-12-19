package server

import (
	"context"
	"sync"
	"time"
)

type wifiEditRetries struct {
	start  sync.Once
	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

func (a *api) scheduleWiFiEdits() {
	if a.runtime.RetryWiFiEdits == nil {
		return
	}
	job := &a.wifiRetries
	job.start.Do(func() {
		ctx, cancel := context.WithCancel(a.logs.Context(context.Background()))
		job.cancel = cancel
		job.wake = make(chan struct{}, 1)
		job.done = make(chan struct{})
		go a.runWiFiRetries(ctx)
	})
	// 一次扫描处理所有网段. 执行期间收到的新请求只需再唤醒一次.
	select {
	case job.wake <- struct{}{}:
	default:
	}
}

func (a *api) runWiFiRetries(ctx context.Context) {
	const first = 5 * time.Second
	defer close(a.wifiRetries.done)
	var timer <-chan time.Time
	var delay time.Duration
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-a.wifiRetries.wake:
			if timer == nil || delay > first {
				delay = first
				timer = time.After(delay)
			}
		case <-timer:
			timer = nil
			if ctx.Err() == nil && a.retryWiFiEdits(ctx) {
				delay = min(delay*2, time.Minute)
				timer = time.After(delay)
			}
		}
	}
}

func (a *api) retryWiFiEdits(ctx context.Context) bool {
	// 仅在实际核对和写入期间持有共享锁. 升级, 配置迁移或重启期间延后重试.
	finish := a.beginActivity(sharedChange)
	if finish == nil {
		return true
	}
	defer finish()
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	return a.runtime.RetryWiFiEdits(ctx)
}

func (job *wifiEditRetries) stop() {
	// 与第一次调度互斥. 先收到关闭通知时, 后续请求将保持任务已关闭的状态.
	job.start.Do(func() {})
	if job.cancel != nil {
		job.cancel()
		<-job.done
	}
}
