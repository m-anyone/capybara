package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"capybara/internal/openwrt"
)

type setupStatus struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

type trafficTask struct {
	mu       sync.Mutex
	status   setupStatus
	done     chan struct{}
	stopping bool
}

func (a *api) trafficSetup(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !allowWrite(w, r) {
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	// GET 默认属于安全方法, 查询安装进度也核对浏览器提供的来源.
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 0)); err != nil || r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	status, ok := a.taskStatus(r.Method == http.MethodPost)
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost {
		w.WriteHeader(http.StatusAccepted)
	}
	_ = json.NewEncoder(w).Encode(status)
}

// 所有登录会话共享一个安装任务. 状态切换和启动在同一把锁下完成.
func (a *api) taskStatus(start bool) (setupStatus, bool) {
	job := &a.setup
	job.mu.Lock()
	defer job.mu.Unlock()
	if start && job.stopping {
		return setupStatus{}, false
	}
	if start && job.done == nil {
		if !a.migration.TryRLock() {
			return setupStatus{}, false
		}
		job.status = setupStatus{State: "running"}
		job.done = make(chan struct{})
		go a.runTrafficSetup()
	}
	if job.status.State == "" {
		return setupStatus{State: "idle"}, true
	}
	return job.status, true
}

func (a *api) runTrafficSetup() {
	defer a.migration.RUnlock()
	// 浏览器关闭页面后继续完成安装, 独立限定操作时长.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	err := a.router.SetupTraffic(ctx)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	result := setupStatus{State: "success"}
	if err != nil {
		result = setupStatus{State: "failed", Reason: setupReason(err)}
	} else {
		a.traffic.Invalidate()
	}
	job := &a.setup
	job.mu.Lock()
	job.status = result
	close(job.done)
	job.done = nil
	job.mu.Unlock()
}

func setupReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, openwrt.ErrPackageInstall), errors.Is(err, openwrt.ErrNLBWMissing):
		return "install"
	case errors.Is(err, openwrt.ErrTrafficConfig):
		return "config"
	case errors.Is(err, openwrt.ErrTrafficStart), errors.Is(err, openwrt.ErrNLBWStopped):
		return "start"
	default:
		return "unknown"
	}
}

// WaitForSetup 在 HTTP 停止接收请求后等待已启动的系统包操作收尾.
func (a *api) WaitForSetup() {
	job := &a.setup
	job.mu.Lock()
	job.stopping = true
	done := job.done
	job.mu.Unlock()
	if done != nil {
		<-done
	}
}
