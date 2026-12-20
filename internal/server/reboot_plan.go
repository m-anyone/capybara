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
	var plan store.RebootPlan
	if write {
		// 指针区分显式关闭和 JSON null, 避免错误请求把计划关闭.
		var enabled *bool
		if !readObject(w, r, 512, map[string]any{
			"enabled": &enabled, "time": &plan.Time, "days": &plan.Days,
		}) {
			return
		}
		if enabled == nil || !plan.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		plan.Enabled = *enabled
		// 首次启用计划需要启动 cron 并核对自启和运行状态, 为完整操作预留响应时间.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Second))
	}

	// 写入前先取得设备本地时间, 浏览器根据路由器的时区展示计划.
	ctx := r.Context()
	now, err := a.router.LocalTime(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	if write {
		if err := a.router.SetRebootPlan(ctx, plan); err != nil {
			cronFailure(w, err)
			return
		}
		// 手动保存成功也完成旧计划的交接. 管理请求断开时仍清理待迁移记录.
		if a.pendingPlan.Swap(nil) != nil {
			if err := a.db.ClearLegacyRebootPlan(context.WithoutCancel(ctx)); err != nil {
				failure(w, err)
				return
			}
		}
	}
	plan, issue, err := a.readRebootPlan(ctx)
	if err != nil {
		cronFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		store.RebootPlan
		RouterTime time.Time `json:"routerTime"`
		CronIssue  string    `json:"cronIssue,omitempty"`
	}{plan, now, issue})
}

func cronFailure(w http.ResponseWriter, err error) {
	switch {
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
