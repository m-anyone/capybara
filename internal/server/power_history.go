package server

import (
	"encoding/json"
	"net/http"

	"capybara/internal/store"
)

func (a *api) powerHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	ctx := r.Context()
	info, err := a.router.BootInfo(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	history, err := a.db.PowerHistory(ctx, info.ID)
	if err != nil {
		failure(w, err)
		return
	}
	// 本次时间直接取自内核, 切换时区或校时后会随系统更新. SQLite 仅提供上次关机及更早的记录.
	current := store.PowerCycle{Started: info.Started, Current: true}
	history = append([]store.PowerCycle{current}, history...)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		History []store.PowerCycle `json:"history"`
	}{history})
}
