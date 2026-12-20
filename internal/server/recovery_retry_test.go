package server

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/update"
)

func TestRecoveryGuardAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		fail := errors.New("temporary")
		upgrades, clean := 0, 0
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
		h.AdoptSystemConfig(t.Context())
		tasks := h.recoveryStatus().Tasks
		if len(tasks) != 2 || tasks[0].ID != "reboot" || tasks[1].ID != "update" {
			t.Fatal(tasks)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if upgrades != 2 || clean != 2 || len(h.recoveryStatus().Tasks) != 0 {
			t.Fatal(upgrades, clean, h.recoveryStatus())
		}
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
		report := h.recoveryStatus()
		if len(report.Tasks) != 1 || report.Tasks[0].ID != "update" || report.Tasks[0].State != "blocked" || attempts != 1 {
			t.Fatal(report, attempts)
		}
	})
}

// 独占恢复等待正在运行的共享任务释放活动锁, 随后立即接手.
func TestRecoveryWorkerHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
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
		cleaned := false
		h.runtime.FinishUpdate = func() error { cleaned = true; return nil }
		h.scheduleRecovery(recoverUpdate)
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if cleaned {
			t.Fatal("overlapped exclusive recovery")
		}
		close(resume)
		synctest.Wait()
		if !cleaned {
			t.Fatal("missed handoff")
		}
	})
}
