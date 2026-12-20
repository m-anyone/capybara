package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func (a *api) rebootPlan(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	write := r.Method == http.MethodPut
	var expected, target store.RebootPlan
	if write {
		// 原计划与目标都要求显式提供启用状态. 原计划沿用备份中单个计划的严格解码.
		var enabled *bool
		if !readObject(w, r, 512, map[string]any{
			"enabled": &enabled, "time": &target.Time, "days": &target.Days,
			"expected": (*backupPlan)(&expected),
		}) {
			return
		}
		if enabled == nil || !target.Valid() || !expected.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		target.Enabled = *enabled
		// 首次启用计划需要启动 cron 并核对自启和运行状态, 为完整操作预留响应时间.
		if !a.prepareConfigWrite(w, r.Context(), importPlanStep, 45*time.Second, nil) {
			return
		}
	}

	// 写入前先取得设备本地时间, 浏览器根据路由器的时区展示计划.
	ctx := r.Context()
	now, err := a.router.LocalTime(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	if write {
		if err := a.saveRebootPlan(ctx, expected, target); err != nil {
			cronFailure(w, err)
			return
		}
	}
	plan, issue, err := a.readRebootPlan(ctx)
	if err != nil {
		cronFailure(w, err)
		return
	}
	// 释放 cron 写锁后可能已有另一端完成保存. 仅确认仍与本次目标一致的结果.
	if write && !plan.Equal(target) {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		store.RebootPlan
		RouterTime time.Time `json:"routerTime"`
		CronIssue  string    `json:"cronIssue,omitempty"`
	}{plan, now, issue})
}

func (a *api) saveRebootPlan(ctx context.Context, expected, target store.RebootPlan) error {
	if a.pendingPlan.Load() == nil {
		return a.router.SetRebootPlan(ctx, expected, target)
	}

	// 首次交接时页面展示的是待迁移计划. 串行核对和清理它, 让并发请求使用交接后的实际值.
	a.planHandoff.Lock()
	defer a.planHandoff.Unlock()
	if old := a.pendingPlan.Load(); old != nil {
		current, _, err := a.systemRebootPlan(ctx)
		if err != nil {
			return err
		}
		if current.Equal(store.DefaultRebootPlan()) {
			if !expected.Equal(*old) {
				return openwrt.ErrRebootPlanChanged
			}
			expected = current
		}
	}
	if err := a.router.SetRebootPlan(ctx, expected, target); err != nil {
		return err
	}
	if a.pendingPlan.Swap(nil) != nil {
		return a.db.ClearLegacyRebootPlan(context.WithoutCancel(ctx))
	}
	return nil
}

func cronFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, openwrt.ErrRebootPlanChanged):
		w.WriteHeader(http.StatusPreconditionFailed)
	case errors.Is(err, openwrt.ErrCronConflict):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, openwrt.ErrCronMissing):
		w.WriteHeader(http.StatusFailedDependency)
	case errors.Is(err, openwrt.ErrCronRollback):
		w.WriteHeader(http.StatusInternalServerError)
	default:
		failure(w, err)
	}
}
