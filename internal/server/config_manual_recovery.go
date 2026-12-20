package server

import (
	"context"
	"net/http"
	"time"
)

// 四个设置页在鉴权和参数校验后调用. setting 持有迁移读锁, 本次写入结束前只会减少待恢复项.
func (a *api) prepareConfigWrite(w http.ResponseWriter, ctx context.Context, step int, timeout time.Duration, validate func() (bool, error)) bool {
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(timeout)
	_ = controller.SetWriteDeadline(deadline)
	selected := 1 << step
	pending, err := a.db.PendingConfigImportSteps(ctx)
	if err != nil {
		a.scheduleImportRecovery()
		return retryImportRecovery(w)
	}
	if pending&selected == 0 {
		return true
	}
	_ = controller.SetWriteDeadline(deadline.Add(importRecoveryTimeout))
	// 时区需要额外查询设备支持的选项, 先验证请求再执行恢复.
	if validate != nil {
		valid, err := validate()
		if err != nil {
			a.scheduleImportRecovery()
			return retryImportRecovery(w)
		}
		if !valid {
			w.WriteHeader(http.StatusBadRequest)
			return false
		}
	}
	if err := a.recoverBeforeSave(ctx, selected); err != nil {
		a.scheduleImportRecovery()
		return retryImportRecovery(w)
	}
	return true
}

func retryImportRecovery(w http.ResponseWriter) bool {
	w.Header().Set("X-Capybara-Import-Pending", "1")
	w.WriteHeader(http.StatusServiceUnavailable)
	return false
}

// 多个设置页可能同时处理同一条导入记录. 从重新读取到落盘串行执行, 防止旧进度覆盖新进度.
func (a *api) recoverBeforeSave(ctx context.Context, selected int) error {
	ctx, cancel := context.WithTimeout(ctx, importRecoveryTimeout)
	defer cancel()
	select {
	case a.importGate <- struct{}{}:
		defer func() { <-a.importGate }()
		return a.recoverImportSteps(ctx, selected)
	case <-ctx.Done():
		return ctx.Err()
	}
}
