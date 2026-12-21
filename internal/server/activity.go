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
	packageChange
	firmwareInstall
)

// 普通设置写入共享活动锁, 端口切换和服务升级等操作独占活动锁.
func (a *api) setting(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete:
			finish := a.beginActivity(w, sharedChange)
			if finish == nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			defer finish()
		}
		next(w, r)
	}
}

// 进程内协调独占与共享操作, 同时向独立运行的 cron 声明系统忙.
// 异步操作从接受请求到实际完成始终持锁. 任一把锁不可用时立即放弃本次写入.
func (a *api) beginActivity(w http.ResponseWriter, mode activityMode) func() {
	try, unlock := a.activity.TryRLock, a.activity.RUnlock
	if mode == exclusiveChange || mode == firmwareInstall {
		try, unlock = a.activity.TryLock, a.activity.Unlock
	}
	if !try() {
		return nil
	}
	// 构建固件使用本机软件包清单. 构建期间只排斥其他软件包操作, 普通配置仍可保存.
	if mode == packageChange {
		if !a.packages.TryLock() {
			unlock()
			return nil
		}
		unlock = func() {
			a.packages.Unlock()
			a.activity.RUnlock()
		}
	}
	acquire := rebootlock.Activity
	if mode == firmwareInstall {
		// 刷写固件同时触发系统重启, 与独立进程的安装和迁移互斥.
		acquire = rebootlock.Reboot
	}
	file, err := acquire(activityPath)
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
