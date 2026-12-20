package server

import (
	"context"
	"errors"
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
		if w := confirmedImport(t, h, c, backupV1); w.Code != http.StatusServiceUnavailable || w.Header().Get("X-Capybara-Import-Pending") != "1" {
			t.Fatal(w.Code)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		// 后台自动衔接时区恢复和剩余导入回滚. 重启服务后只需核对时区.
		if !slices.Equal(r.events, []string{"apply", "rollback", "recover", "rollback"}) || r.zone != "UTC" || r.hostname != "before" {
			t.Fatal(r.events, r.zone, r.hostname)
		}
		if row, err := h.db.PendingConfigImport(t.Context()); err != nil || row != nil {
			t.Fatal(row, err)
		}
		h.AdoptSystemConfig(t.Context())
		if !slices.Equal(r.events[4:], []string{"recover"}) {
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

func TestTimezoneRevisionAfterImportRollback(t *testing.T) {
	h, r, before := interruptedImport(t, 3)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if err := h.db.SetConfigImportPending(t.Context(), 1<<importTimezoneStep); err != nil {
		t.Fatal(err)
	}
	// 清理待恢复项后, 原临时时区对应的版本已过期. 重新确认才应用手动请求.
	body := `{"zone":"Asia/Shanghai","revision":"` + shanghaiRevision + `"}`
	if w := settingRequest(h, c, zonePath, "PUT", body, nil); w.Code != 412 || r.zone != before.Timezone || r.writes != 1 {
		t.Fatalf("after rollback: HTTP %d, zone=%s, writes=%d", w.Code, r.zone, r.writes)
	}
	checkPendingSteps(t, h, 0)
	if w := settingRequest(h, c, zonePath, "PUT", zoneBody, nil); w.Code != 200 || r.zone != "Asia/Shanghai" || r.writes != 2 {
		t.Fatalf("confirmed save: HTTP %d, zone=%s, writes=%d", w.Code, r.zone, r.writes)
	}
}

func TestManualHostnameRecoveryWaitsForTimezone(t *testing.T) {
	ctx := t.Context()
	saved := "original"
	r := &fakeRouter{hostname: "temporary", configuredHostname: &saved, zone: "UTC"}
	h := newHandler(t, r).(*api)
	defer h.WaitForSetup()
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	current, err := h.snapshot(ctx, r.zone)
	if err != nil {
		t.Fatal(err)
	}
	before, err := current.system().snapshot()
	if err != nil {
		t.Fatal(err)
	}
	next := current.backupConfig
	next.Hostname, next.Timezone = "imported", "Asia/Shanghai"
	target, err := next.system().snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.db.BeginConfigImport(ctx, before, target); err != nil {
		t.Fatal(err)
	}
	const pending = 1<<importHostnameStep | 1<<importTimezoneStep
	if err := h.db.SetConfigImportPending(ctx, pending); err != nil {
		t.Fatal(err)
	}
	r.hostname, r.configuredHostname, r.zone = next.Hostname, nil, next.Timezone
	r.zoneErr = errors.New("timezone busy")
	body := `{"hostname":"edited","expectedHostname":"imported","expectedConfigured":"imported"}`
	if w := putHostname(h, c, body, nil); w.Code != 503 || r.writes != 0 {
		t.Fatalf("premature rename: %d, writes=%d", w.Code, r.writes)
	}
	checkPendingSteps(t, h, pending)
	// 还原原先的两个名称后, 旧表单需要重新核对.
	r.zoneErr = nil
	if w := putHostname(h, c, body, nil); w.Code != 412 || r.zone != current.Timezone || r.hostnameState() != current.names {
		t.Fatalf("after recovery: %d, names=%+v, zone=%s", w.Code, r.hostnameState(), r.zone)
	}
	checkPendingSteps(t, h, 0)
}
