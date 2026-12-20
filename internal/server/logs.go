package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"capybara/internal/diagnostics"
)

type logState struct {
	ServerTime time.Time  `json:"serverTime"`
	DebugUntil *time.Time `json:"debugUntil"`
}

type logReader func(context.Context) ([]diagnostics.Entry, error)

func (a *api) logState() logState {
	now, until := a.logs.Status()
	return logState{now, until}
}

// 和路由器设置共用会话校验. 日志筛选与导出只处理这里返回的安全字段.
func (a *api) logsPage(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodPut {
		var enabled *bool
		var expected *time.Time
		if !readObject(w, r, 128, map[string]any{"debug": &enabled, "expectedDebugUntil": &expected}) {
			return
		}
		if enabled == nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if *enabled {
			setAction(w, "service.debug_on")
		} else {
			setAction(w, "service.debug_off")
		}
		now, until, ok := a.logs.SetDebug(expected, *enabled)
		if !ok {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(logState{now, until})
		return
	}
	// 限制 logread 并发数, 避免多个浏览器轮询耗尽进程资源.
	select {
	case a.reading <- struct{}{}:
		defer func() { <-a.reading }()
	default:
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	entries, err := a.readLogs(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		logState
		Entries []diagnostics.Entry `json:"entries"`
	}{a.logState(), entries})
}
