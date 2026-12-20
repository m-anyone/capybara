package server

import (
	"bytes"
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
		// 严格校验原计划和目标, 区分显式关闭和缺少启用状态.
		var snapshot json.RawMessage
		var enabled, oldEnabled *bool
		if !readObject(w, r, 512, map[string]any{
			"enabled": &enabled, "time": &target.Time, "days": &target.Days,
			"expected": &snapshot,
		}) {
			return
		}
		if !decodeFields(json.NewDecoder(bytes.NewReader(snapshot)), map[string]any{
			"enabled": &oldEnabled, "time": &expected.Time, "days": &expected.Days,
		}) || enabled == nil || oldEnabled == nil || !target.Valid() || !expected.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		expected.Enabled, target.Enabled = *oldEnabled, *enabled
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
		if err := a.router.SetRebootPlan(ctx, expected, target); err != nil {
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
