package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/update"
)

// 模拟导入已写入 cron 时断电. 首次开机核对 cron 暂时失败, 其它配置独立恢复.
func TestRecoveryAfterImportPowerLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, r, before := interruptedImport(t, 4)
		defer h.WaitForSetup()
		var paused bool
		h.runtime.PauseReboot = func(pause bool) error { paused = pause; return nil }
		r.cronErr = errors.New("temporary")
		h.AdoptSystemConfig(t.Context())
		h.migration.Lock()
		r.cronErr = nil
		wasPaused := paused
		h.migration.Unlock()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		report := readRecovery(t, h, c)
		if !wasPaused || len(report.Tasks) != 1 || report.Tasks[0].ID != "import" || !slices.Equal(report.Tasks[0].Steps, []string{"reboot"}) {
			t.Fatal(wasPaused, report)
		}
		if w := configRequest(h, c, "GET", "", nil); w.Code != 503 || w.Header().Get("X-Capybara-Import-Pending") != "1" {
			t.Fatal(w.Code)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if paused || len(readRecovery(t, h, c).Tasks) != 0 || !r.plan.Equal(before.App.RebootPlan) {
			t.Fatal(paused, r.plan)
		}
		checkPendingSteps(t, h, 0)
		w := configRequest(h, c, "GET", "", nil)
		cfg, err := parseBackup(w.Body.Bytes())
		if w.Code != 200 || err != nil || !cfg.App.RebootPlan.Equal(before.App.RebootPlan) {
			t.Fatal("inconsistent backup", err)
		}
		writes := r.writes
		time.Sleep(24 * time.Hour)
		if writes != r.writes {
			t.Fatal("unexpected re-application")
		}
	})
}

func TestRecoveryGuardAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, r, before := interruptedImport(t, 4)
		defer h.WaitForSetup()
		fail := errors.New("temporary")
		var paused bool
		upgrades, clear, clean := 0, 0, 0
		h.runtime.UpgradeRebootGuard = func(context.Context) error {
			upgrades++
			if upgrades == 1 {
				return fail
			}
			return nil
		}
		h.runtime.FinishUpdate = func() error {
			clean++
			if clean == 1 {
				return fail
			}
			return nil
		}
		h.runtime.PauseReboot = func(pause bool) error {
			if !pause {
				clear++
				if clear == 1 {
					return fail
				}
			}
			paused = pause
			return nil
		}
		h.AdoptSystemConfig(t.Context())
		h.migration.Lock()
		waiting := paused && r.plan.Enabled && r.hostname == before.Hostname
		h.migration.Unlock()
		if !waiting {
			t.Fatal("expected only dependent steps to wait")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if upgrades != 2 || clean != 2 || clear != 2 || paused || !r.plan.Equal(before.App.RebootPlan) || len(h.recoveryStatus(t.Context()).Tasks) != 0 {
			t.Fatal(upgrades, clean, clear, paused, r.plan, h.recoveryStatus(t.Context()))
		}
		checkPendingSteps(t, h, 0)
	})
}

func TestRecoveryUpgradeConflict(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		var attempts int
		h.runtime.FinishUpdate = func() error { attempts++; return update.ErrCleanupConflict }
		h.AdoptSystemConfig(t.Context())
		time.Sleep(time.Hour)
		report := h.recoveryStatus(t.Context())
		if len(report.Tasks) != 1 || report.Tasks[0].ID != "update" || report.Tasks[0].State != "blocked" || attempts != 1 {
			t.Fatal(report, attempts)
		}
	})
}

func TestRecoveryImportPauseOrdering(t *testing.T) {
	for _, fault := range []bool{false, true} {
		r := &fakeRouter{zone: "UTC", hostname: "before"}
		h := newHandler(t, r).(*api)
		var paused bool
		h.runtime.PauseReboot = func(pause bool) error {
			if pause && !paused && (r.zone != "UTC" || r.plan.Enabled) {
				t.Fatal("protected too late")
			}
			if pause && fault {
				return errors.New("storage")
			}
			if !pause {
				if _, pending, err := h.db.ConfigImportStatus(t.Context()); err != nil || pending {
					t.Fatal("released before commit")
				}
			}
			paused = pause
			return nil
		}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		w := confirmedImport(t, h, c, strings.Replace(backupV1, `"enabled":false`, `"enabled":true`, 1))
		if paused || !fault && (w.Code != 204 || !r.plan.Enabled) || fault && (w.Code < 400 || r.zone != "UTC" || r.plan.Enabled || r.hostname != "before") {
			t.Fatal(fault, w.Code, r.plan, paused)
		}
		h.WaitForSetup()
	}
}

// 独占恢复与共享恢复同一轮到期时, 交接执行. 等待中的任务在停止时一起取消.
func TestRecoveryWorkerHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, r, before := interruptedImport(t, 4)
		defer h.WaitForSetup()
		resume := make(chan struct{})
		h.runtime.RetryWiFi = func(ctx context.Context) bool {
			select {
			case <-ctx.Done():
			case <-resume:
			}
			return false
		}
		h.runtime.WiFiRecoveryStatus = func() openwrt.WiFiRecovery { return openwrt.WiFiRetry }
		h.scheduleWiFiRecovery()
		time.Sleep(time.Second)
		h.scheduleImportRecovery()
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if !r.plan.Enabled {
			t.Fatal("overlapped exclusive recovery")
		}
		close(resume)
		synctest.Wait()
		if !r.plan.Equal(before.App.RebootPlan) {
			t.Fatal("missed handoff")
		}
	})
}
