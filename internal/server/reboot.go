package server

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/rebootlock"
)

const rebootCooldown = rebootlock.PendingSeconds * time.Second

type rebootGuard struct {
	mu   sync.Mutex
	next time.Time
}

func (a *api) reboot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !allowWrite(w, r) || !a.authorized(w, r, sessionID(r)) {
		return
	}
	// 请求只表达确认重启, 包括分块传输在内都要求空请求体.
	if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 0)); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// 同一服务的所有会话共享手动重启保护. 并发请求立即返回, 避免排队重复执行.
	if !a.manual.mu.TryLock() {
		retryReboot(w, rebootCooldown)
		return
	}
	defer a.manual.mu.Unlock()
	if wait := time.Until(a.manual.next); wait > 0 {
		retryReboot(w, wait)
		return
	}
	// 先完成鉴权和重复请求判断. 抢不到锁时立即返回, 由用户决定何时再次确认.
	if !a.migration.TryLock() {
		w.WriteHeader(http.StatusLocked)
		return
	}
	defer a.migration.Unlock()
	err := rebootlock.Request(activityPath, func() error {
		diagnostics.Info(r.Context(), "reboot.manual", "started")
		// 用户已确认, 浏览器断开时仍由 OpenWrt 客户端的命令超时判定结果.
		return a.router.Reboot(context.WithoutCancel(r.Context()))
	})
	if errors.Is(err, rebootlock.ErrBusy) {
		w.WriteHeader(http.StatusLocked)
		return
	}
	if err != nil {
		failure(w, err)
		return
	}
	a.manual.next = time.Now().Add(rebootCooldown)
	w.WriteHeader(http.StatusAccepted)
}

func retryReboot(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	w.WriteHeader(http.StatusTooManyRequests)
}
