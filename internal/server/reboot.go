package server

import (
	"io"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"capybara/internal/diagnostics"
)

const rebootCooldown = 30 * time.Second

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
	diagnostics.Info(r.Context(), "reboot.manual", "started")
	if err := a.router.Reboot(r.Context()); err != nil {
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
