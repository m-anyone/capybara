package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"capybara/internal/openwrt"
)

func (a *api) timezone(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeSetting(w, r) {
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodPut {
		var zone, revision string
		if !readObject(w, r, 512, map[string]any{"zone": &zone, "revision": &revision}) {
			return
		}
		if zone == "" || !openwrt.ValidRevision(revision) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !a.prepareConfigWrite(w, ctx, importTimezoneStep, 60*time.Second, func() (bool, error) {
			zones, err := a.router.Timezones(ctx)
			return slices.Contains(zones.Zones, zone), err
		}) {
			return
		}
		if err := a.timezoneResult(ctx, a.router.SetTimezone(ctx, revision, zone)); err != nil {
			switch {
			case errors.Is(err, openwrt.ErrTimezonePending):
				w.WriteHeader(http.StatusConflict)
			case errors.Is(err, openwrt.ErrTimezoneChanged), errors.Is(err, openwrt.ErrTimezoneConflict):
				w.WriteHeader(http.StatusPreconditionFailed)
			case errors.Is(err, openwrt.ErrCronStopped):
				w.WriteHeader(http.StatusBadGateway)
			case errors.Is(err, openwrt.ErrInvalidTimezone):
				w.WriteHeader(http.StatusBadRequest)
			default:
				failure(w, err)
			}
			return
		}
	}

	// 写入后重新读取配置和设备时钟, 让返回时间带上生效后的 UTC 偏移.
	zones, err := a.router.Timezones(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	now, err := a.router.LocalTime(ctx)
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		openwrt.Timezones
		RouterTime time.Time `json:"routerTime"`
	}{zones, now})
}
