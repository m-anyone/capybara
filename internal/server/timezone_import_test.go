package server

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
)

type timezoneImportRouter struct {
	*fakeRouter
	events  []string
	pending bool
}

func (r *timezoneImportRouter) ReplaceImportTimezone(ctx context.Context, expected, next string, rollback bool) error {
	if !rollback {
		r.events = append(r.events, "apply")
		r.zone, r.pending = next, true
		return openwrt.ErrTimezonePending
	}
	r.events = append(r.events, "rollback")
	if r.pending {
		return openwrt.ErrTimezonePending
	}
	return r.fakeRouter.ReplaceImportTimezone(ctx, expected, next, true)
}

func (r *timezoneImportRouter) RecoverTimezone(context.Context) error {
	r.events = append(r.events, "recover")
	if r.pending {
		r.zone, r.pending = "UTC", false
	}
	return nil
}

func TestTimezoneRecoveryDuringImport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &timezoneImportRouter{fakeRouter: &fakeRouter{hostname: "before", zone: "UTC"}}
		h := newHandler(t, r.fakeRouter).(*api)
		defer h.WaitForSetup()
		h.router = r
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		if w := configRequest(h, c, "PUT", backupV1, nil); w.Code != http.StatusInternalServerError {
			t.Fatal(w.Code)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if !slices.Equal(r.events, []string{"apply", "rollback", "recover"}) || r.zone != "UTC" || r.hostname != "before" {
			t.Fatal(r.events, r.zone, r.hostname)
		}
		// 后台只恢复时区. 由下一次启动按导入记录核对该步并清除进度.
		if row, err := h.db.PendingConfigImport(t.Context()); err != nil || row == nil || row.Pending != 1<<2 {
			t.Fatal(row, err)
		}
		h.AdoptSystemConfig(t.Context())
		if !slices.Equal(r.events[3:], []string{"recover", "rollback"}) {
			t.Fatal(r.events)
		}
		if row, err := h.db.PendingConfigImport(t.Context()); err != nil || row != nil {
			t.Fatal(row, err)
		}
	})
}

func TestTimezoneRecoveryTriggeredByImportRollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, base, _ := interruptedImport(t, 3)
		defer h.WaitForSetup()
		r := &timezoneImportRouter{fakeRouter: base, pending: true}
		h.router = r
		if err := h.recoverConfigImport(t.Context()); err == nil {
			t.Fatal("missing pending rollback")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if !slices.Equal(r.events, []string{"rollback", "recover"}) || r.zone != "UTC" {
			t.Fatal(r.events, r.zone)
		}
	})
}
