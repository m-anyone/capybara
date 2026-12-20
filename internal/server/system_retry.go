package server

import (
	"context"
	"sync"
	"time"
)

const initialRetry = 5 * time.Second

// 同一类恢复任务只有一个计时器或一个执行者. 计时期间释放配置锁和重启保护锁.
type recoveryQueue struct {
	mu       sync.Mutex
	stopping bool
	workers  sync.WaitGroup
	version  uint64
	jobs     [recoveryCount]recoveryJob
}

type recoveryJob struct {
	timer  *time.Timer
	delay  time.Duration
	cancel context.CancelFunc
	dirty  bool
	ready  bool
}

func (a *api) scheduleRecovery(id recoveryKind) {
	q := &a.recovery
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopping {
		return
	}
	j := &q.jobs[id]
	if j.cancel != nil {
		// 核对期间又发生写入, 本轮结束后按首轮间隔复查一次.
		j.dirty = true
	} else if !j.ready && (j.timer == nil || j.delay > initialRetry) {
		a.armRecoveryLocked(id, initialRetry)
	}
}

func (a *api) armRecoveryLocked(id recoveryKind, delay time.Duration) {
	q := &a.recovery
	j := &q.jobs[id]
	if j.timer != nil {
		j.timer.Stop()
	}
	q.version++
	j.delay = delay
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		// Stop 无法撤回已经调度的回调, 仅允许当前计时器启动任务.
		if q.stopping || j.timer != timer {
			return
		}
		j.timer = nil
		j.ready = true
		a.dispatchRecoveryLocked()
	})
	j.timer = timer
}

// 已到期的任务在同一队列中交接. 例如时区和导入同时到期, 先完成时区核对,
// 交还锁后立即继续导入, 避免两者按相同的退避节奏反复争抢一把锁.
func (a *api) dispatchRecoveryLocked() {
	q := &a.recovery
	exclusive, active := false, false
	for i := range q.jobs {
		if q.jobs[i].cancel != nil {
			active = true
			exclusive = exclusive || recoveryKind(i).mode() == exclusiveChange
		}
	}
	for id := range recoveryCount {
		j := &q.jobs[id]
		if !j.ready || exclusive || (active && id.mode() == exclusiveChange) {
			continue
		}
		j.ready = false
		finish := a.beginActivity(nil, id.mode())
		if finish == nil {
			a.armRecoveryLocked(id, min(j.delay*2, time.Minute))
			continue
		}
		a.startRecoveryLocked(a.logs.Context(context.Background()), id, finish)
		active, exclusive = true, id.mode() == exclusiveChange
	}
}

// 手动和自动操作共用同一执行入口. 调用方已取得当前任务需要的活动锁和调度锁.
func (a *api) startRecoveryLocked(parent context.Context, id recoveryKind, finish func()) {
	q := &a.recovery
	j := &q.jobs[id]
	j.ready = false
	if j.timer != nil {
		j.timer.Stop()
		j.timer = nil
	}
	q.version++
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 35*time.Second)
	j.cancel = cancel
	q.workers.Go(func() {
		defer cancel()
		retry := a.retryRecovery(ctx, id)
		q.mu.Lock()
		defer q.mu.Unlock()
		finish()
		j.cancel = nil
		q.version++
		delay := min(j.delay*2, time.Minute)
		if j.dirty || delay == 0 {
			delay = initialRetry
		}
		if !q.stopping && (retry || j.dirty) {
			a.armRecoveryLocked(id, delay)
		} else {
			j.delay = 0
		}
		j.dirty = false
		if !q.stopping {
			a.dispatchRecoveryLocked()
		}
	})
}

func (q *recoveryQueue) stop() {
	q.mu.Lock()
	q.stopping = true
	for i := range q.jobs {
		j := &q.jobs[i]
		if j.timer != nil {
			j.timer.Stop()
			j.timer = nil
		}
		if j.cancel != nil {
			j.cancel()
		}
	}
	q.mu.Unlock()
	q.workers.Wait()
}
