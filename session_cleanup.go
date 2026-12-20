package main

import (
	"context"
	"time"

	"capybara/internal/diagnostics"
)

const sessionCleanupInterval = 15 * time.Minute

// 即使所有浏览器都已关闭, 也会定期回收过期会话. 停服时先结束维护再移交数据库.
func startSessionCleanup(parent context.Context, maintain func(context.Context) error) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(sessionCleanupInterval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			run, stop := context.WithTimeout(ctx, 5*time.Second)
			err := maintain(run)
			stop()
			if err != nil && ctx.Err() == nil {
				diagnostics.Warn(ctx, "auth.cleanup", "failed", diagnostics.Reason("database"))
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
	}
}
