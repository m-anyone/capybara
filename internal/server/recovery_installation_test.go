package server

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/update"
)

func TestRecoveryInstallationAfterCleanup(t *testing.T) {
	for _, cleanAt := range []int{1, 2} {
		t.Run(fmt.Sprintf("attempt%d", cleanAt), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHandler(t, &fakeRouter{}).(*api)
				defer h.WaitForSetup()
				clean, migrated := 0, 0
				h.runtime.FinishUpdate = func() error {
					clean++
					if clean < cleanAt {
						return errors.New("cleanup interrupted")
					}
					return nil
				}
				h.runtime.MigrateInstallation = func(context.Context) error {
					if clean != cleanAt {
						t.Error("migration before cleanup")
					}
					if h.activity.TryRLock() {
						h.activity.RUnlock()
						t.Error("migration requires exclusive access")
					}
					migrated++
					if migrated <= 2 {
						return errors.New("migration interrupted")
					}
					return nil
				}
				h.AdoptSystemConfig(t.Context())
				if cleanAt > 1 {
					time.Sleep(initialRetry)
					synctest.Wait()
				}
				for _, delay := range []time.Duration{initialRetry, 2 * initialRetry} {
					tasks := h.recoveryStatus().Tasks
					if len(tasks) != 1 || tasks[0] != (recoveryTask{"installation", "waiting"}) {
						t.Fatal(tasks)
					}
					time.Sleep(delay)
					synctest.Wait()
				}
				if clean != cleanAt || migrated != 3 || len(h.recoveryStatus().Tasks) != 0 {
					t.Fatal(h.recoveryStatus(), clean, migrated)
				}
			})
		})
	}
}

func TestRecoveryInstallationManualRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHandler(t, &fakeRouter{}).(*api)
		defer h.WaitForSetup()
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		clean, migrated := 0, 0
		h.runtime.FinishUpdate = func() error {
			clean++
			if clean == 1 {
				return update.ErrCleanupConflict
			}
			return nil
		}
		h.runtime.MigrateInstallation = func(context.Context) error {
			migrated++
			if migrated == 1 {
				return fmt.Errorf("file changed: %w", openwrt.ErrMigrationConflict)
			}
			return nil
		}
		h.AdoptSystemConfig(t.Context())
		for i, id := range []string{"update", "installation"} {
			time.Sleep(time.Minute)
			synctest.Wait()
			report := readRecovery(t, h, c)
			if len(report.Tasks) != 1 || report.Tasks[0] != (recoveryTask{id, "blocked"}) || migrated != i {
				t.Fatal(report, clean, migrated)
			}
			body := `{"id":"` + id + `","expected":"` + report.Revision + `"}`
			send := func() int {
				return settingRequest(h, c, recoveryPath, "POST", body, archiveHeaders).Code
			}
			h.activity.RLock()
			busy := send()
			h.activity.RUnlock()
			if busy != 503 || send() != 202 {
				t.Fatal(id, busy, h.recoveryStatus())
			}
			synctest.Wait()
			if send() != 412 {
				t.Fatal("stale retry", id)
			}
		}
		if clean != 2 || migrated != 2 || len(readRecovery(t, h, c).Tasks) != 0 {
			t.Fatal(h.recoveryStatus(), clean, migrated)
		}
	})
}
