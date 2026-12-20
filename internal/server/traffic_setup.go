package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

type setupStatus struct {
	RequestID string `json:"requestId,omitempty"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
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
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var expected string
	if r.Method == http.MethodPost {
		var ok bool
		expected, ok = readField(w, r, "expected", 128)
		if !ok {
			return
		}
		if !openwrt.ValidTrafficSetupExpectation(expected) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	} else if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 0)); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	status, ok := a.taskStatus(w, r.Context(), expected)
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
func (a *api) taskStatus(w http.ResponseWriter, ctx context.Context, expected string) (setupStatus, bool) {
	start := expected != ""
	job := &a.setup
	job.mu.Lock()
	defer job.mu.Unlock()
	if start && job.stopping {
		return setupStatus{}, false
	}
	if start && job.done == nil {
		finish := a.beginActivity(w, sharedChange)
		if finish == nil {
			return setupStatus{}, false
		}
		job.status = setupStatus{State: "running"}
		job.done = make(chan struct{})
		// 任务只在首次接收时记录一次, 同一编号用于后台执行和失败反馈.
		diagnostics.Info(ctx, "traffic.setup", "started")
		go a.runTrafficSetup(context.WithoutCancel(ctx), expected, finish)
	}
	if job.status.State == "" {
		return setupStatus{State: "idle"}, true
	}
	return job.status, true
}

func (a *api) runTrafficSetup(parent context.Context, expected string, finish func()) {
	start := time.Now()
	// 浏览器关闭页面后继续完成安装, 独立限定操作时长.
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	err := a.router.SetupTraffic(ctx, expected)
	if err == nil {
		err = a.scheduleTraffic(ctx)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	result := setupStatus{State: "success"}
	if errors.Is(err, openwrt.ErrTrafficSetupChanged) {
		// 轮询端收到 changed 后重新读取服务状态, 等待用户选择当前操作.
		result.State = "changed"
		a.traffic.Invalidate()
		diagnostics.Warn(ctx, "traffic.setup", "skipped", diagnostics.Reason("conflict"), diagnostics.Elapsed(start))
	} else if err != nil {
		result = setupStatus{State: "failed", Reason: setupReason(err), RequestID: diagnostics.RequestID(ctx)}
		diagnostics.Error(ctx, "traffic.setup", "failed", diagnostics.Reason(result.Reason), diagnostics.Elapsed(start))
	} else {
		diagnostics.Info(ctx, "traffic.setup", "success", diagnostics.Elapsed(start))
		a.traffic.Invalidate()
	}
	job := &a.setup
	job.mu.Lock()
	// 先释放安装占用, 再向轮询者发布完成状态.
	finish()
	job.status = result
	close(job.done)
	job.done = nil
	job.mu.Unlock()
}

func (a *api) scheduleTraffic(ctx context.Context) error {
	if a.runtime.ScheduleTraffic == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := a.runtime.ScheduleTraffic(ctx); err != nil {
		diagnostics.Error(ctx, "traffic.schedule", "failed", diagnostics.Reason("config"))
		return openwrt.ErrTrafficConfig
	}
	return nil
}

func setupReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, openwrt.ErrPackageInstall), errors.Is(err, openwrt.ErrNLBWMissing):
		return "install"
	case errors.Is(err, openwrt.ErrTrafficConfig), errors.Is(err, openwrt.ErrNLBWMismatch):
		return "config"
	case errors.Is(err, openwrt.ErrTrafficStart), errors.Is(err, openwrt.ErrNLBWStopped):
		return "start"
	default:
		return "unknown"
	}
}

// WaitForSetup 在 HTTP 停止接收请求后关闭后台任务, 再移交更新保护锁.
func (a *api) WaitForSetup() {
	stopRetries(&a.wifiRetries, &a.limitRetries, &a.zoneRetries)
	a.traffic.Stop()
	a.updates.stop()
	job := &a.setup
	job.mu.Lock()
	job.stopping = true
	done := job.done
	job.mu.Unlock()
	if done != nil {
		<-done
	}
}
