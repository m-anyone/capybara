package server

import (
	"encoding/json"
	"net/http"
	"time"

	"capybara/internal/store"
)

func (a *api) rebootPlan(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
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
	}

	// 写入前先取得设备本地时间, 浏览器根据路由器的时区展示计划.
	ctx := r.Context()
	now, err := a.router.LocalTime(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	if write {
		if err := a.db.SetRebootPlan(ctx, plan); err != nil {
			failure(w, err)
			return
		}
	}
	plan, err = a.db.RebootPlan(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		store.RebootPlan
		RouterTime time.Time `json:"routerTime"`
	}{plan, now})
}
