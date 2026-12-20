package server

import (
	"errors"
	"net/http"

	"capybara/internal/rebootlock"
)

var activityPath = rebootlock.Path

type activityMode int

const (
	sharedChange activityMode = iota
	exclusiveChange
)

// 进程内沿用配置迁移互斥规则, 同时向独立运行的 cron 声明系统忙.
// 异步操作从接受请求到实际完成始终持锁. 任一把锁不可用时立即放弃本次写入.
func (a *api) beginActivity(w http.ResponseWriter, mode activityMode) func() {
	try, unlock := a.migration.TryRLock, a.migration.RUnlock
	if mode == exclusiveChange {
		try, unlock = a.migration.TryLock, a.migration.Unlock
	}
	if !try() {
		return nil
	}
	file, err := rebootlock.Activity(activityPath)
	if err != nil {
		unlock()
		if w != nil && errors.Is(err, rebootlock.ErrPending) {
			w.Header().Set("X-Capybara-Reboot-Pending", "1")
		}
		return nil
	}
	return func() {
		file.Close()
		unlock()
	}
}
