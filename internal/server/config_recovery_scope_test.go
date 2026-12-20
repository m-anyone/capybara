package server

import (
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func checkPendingSteps(t *testing.T, h *api, want int) {
	t.Helper()
	if mask, err := h.db.PendingConfigImportSteps(t.Context()); err != nil || mask != want {
		t.Fatalf("pending=%04b, want %04b, err=%v", mask, want, err)
	}
}

const interruptedPlanJSON = `{"enabled":true,"time":"04:00","days":[1,7]}`

func TestManualRecoveryScope(t *testing.T) {
	h, r, before := interruptedImport(t, 4)
	defer h.WaitForSetup()
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	// 读取和无效请求应保留全部进度.
	if settingRequest(h, c, zonePath, "GET", "", nil).Code != 200 ||
		settingRequest(h, c, zonePath, "PUT", `{"zone":"Unknown","revision":"`+shanghaiRevision+`"}`, nil).Code != 400 ||
		planRequest(h, nil, "PUT", planBody, nil).Code != 401 ||
		putHostname(h, c, "{}", nil).Code != 400 || r.writes != 0 {
		t.Fatal("read or invalid request started recovery")
	}
	checkPendingSteps(t, h, allImportSteps)

	// 时区暂时无法写入, 保留时区原值和所有步骤. 其他项仍可独立恢复和编辑.
	r.writeErr = errors.New("unavailable")
	if w := settingRequest(h, c, zonePath, "PUT", zoneBody, nil); w.Code != 503 ||
		w.Header().Get("X-Capybara-Import-Pending") != "1" || r.zone != "Asia/Shanghai" {
		t.Fatalf("failed recovery: %d, zone=%s", w.Code, r.zone)
	}
	checkPendingSteps(t, h, allImportSteps)
	r.writeErr = nil
	r.zoneErr = errors.New("zone unavailable")
	// 计划回滚后表单原值已过期, 继续走原有的冲突核对流程.
	if w := planRequest(h, c, "PUT", planChange(interruptedPlanJSON, enabledPlanJSON), nil); w.Code != 412 ||
		!r.plan.Equal(before.App.RebootPlan) || r.hostname != "Office-Router" || r.hosts[0].Name != "office.lan" {
		t.Fatalf("unexpected rollback: status=%d, router=%+v", w.Code, r)
	}
	checkPendingSteps(t, h, allImportSteps&^(1<<importPlanStep))
	if w := planRequest(h, c, "PUT", planChange(defaultPlanJSON, interruptedPlanJSON), nil); w.Code != 200 {
		t.Fatal("confirmed edit", w.Code)
	}
	r.zoneErr = nil
	h.AdoptSystemConfig(t.Context())
	if !r.plan.Enabled || r.zone != before.Timezone || r.hostname != before.Hostname {
		t.Fatalf("recovery overwrote later change: %+v", r)
	}
	checkPendingSteps(t, h, 0)
}

func TestManualRecoveryConcurrentProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, r, _ := interruptedImport(t, 4)
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		const both = 1<<importHostnameStep | 1<<importPlanStep
		if err := h.db.SetConfigImportPending(t.Context(), both); err != nil {
			t.Fatal(err)
		}
		// 两项请求同时读到旧的恢复进度. 只有待恢复的写入需等待, 其他设置仍可在此期间保存.
		h.importGate <- struct{}{}
		results := make(chan int, 2)
		go func() {
			body := `{"hostname":"old-device","expectedHostname":"Office-Router","expectedConfigured":"Office-Router"}`
			results <- putHostname(h, c, body, nil).Code
		}()
		go func() {
			results <- planRequest(h, c, "PUT", planChange(interruptedPlanJSON, defaultPlanJSON), nil).Code
		}()
		synctest.Wait()
		if len(results) != 0 || r.writes != 0 {
			t.Fatal("started recovery before acquiring the lock")
		}
		w := settingRequest(h, c, zonePath, "PUT", `{"zone":"UTC","revision":"`+shanghaiRevision+`"}`, nil)
		export := configRequest(h, c, "GET", "", nil)
		if w.Code != 200 || r.zone != "UTC" || export.Code != 503 || export.Header().Get("X-Capybara-Import-Pending") != "1" {
			t.Fatal("independent setting or import lock")
		}
		checkPendingSteps(t, h, both)
		<-h.importGate
		for range 2 {
			if code := <-results; code != 200 {
				t.Fatal(code)
			}
		}
		checkPendingSteps(t, h, 0)
		if row, err := h.db.PendingConfigImport(t.Context()); err != nil || row != nil {
			t.Fatal("pending steps resurrected", err)
		}
	})
}

func TestManualRecoveryAfterTimezoneRetry(t *testing.T) {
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
		if r.zone != "UTC" || r.pending {
			t.Fatal("background recovery did not finish")
		}
		checkPendingSteps(t, h, 0)
		if w := settingRequest(h, c, zonePath, "PUT", zoneBody, nil); w.Code != 200 {
			t.Fatal(w.Code)
		}
		checkPendingSteps(t, h, 0)
		h.AdoptSystemConfig(t.Context())
		if r.zone != "Asia/Shanghai" {
			t.Fatalf("startup undid saved timezone: %s", r.zone)
		}
	})
}
