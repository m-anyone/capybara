package server

import (
	"context"
	"sync"
	"time"
)

// 每类恢复任务独立计时和执行, 同类任务始终只有一个执行者.
type systemRetries struct {
	start  sync.Once
	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

func (a *api) scheduleWiFiEdits() {
	a.scheduleRetry(&a.wifiRetries, a.runtime.RetryWiFiEdits)
}

func (a *api) scheduleRetry(job *systemRetries, retry func(context.Context) bool) {
	if retry == nil {
		return
	}
	job.start.Do(func() {
		ctx, cancel := context.WithCancel(a.logs.Context(context.Background()))
		job.cancel = cancel
		job.wake = make(chan struct{}, 1)
		job.done = make(chan struct{})
		go a.runRetries(ctx, job, retry)
	})
	// 每次恢复都核对整套配置. 执行期间收到的新请求只需再唤醒一次.
	select {
	case job.wake <- struct{}{}:
	default:
	}
}

func (a *api) runRetries(ctx context.Context, job *systemRetries, retry func(context.Context) bool) {
	const first = 5 * time.Second
	defer close(job.done)
	var timer <-chan time.Time
	var delay time.Duration
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-job.wake:
			if timer == nil || delay > first {
				delay = first
				timer = time.After(delay)
			}
		case <-timer:
			timer = nil
			if ctx.Err() == nil && a.retrySystemChange(ctx, retry) {
				delay = min(delay*2, time.Minute)
				timer = time.After(delay)
			}
		}
	}
}

func (a *api) retrySystemChange(ctx context.Context, retry func(context.Context) bool) bool {
	// 仅在实际核对和写入期间持有共享锁. 升级, 配置迁移或重启期间延后重试.
	finish := a.beginActivity(nil, sharedChange)
	if finish == nil {
		return true
	}
	defer finish()
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	return retry(ctx)
}

func stopRetries(jobs ...*systemRetries) {
	// 与首次调度互斥. 先取消所有任务, 再等待它们释放各自持有的系统锁.
	for _, job := range jobs {
		job.start.Do(func() {})
		if job.cancel != nil {
			job.cancel()
		}
	}
	for _, job := range jobs {
		if job.done != nil {
			<-job.done
		}
	}
}
