package server

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/diagnostics"
)

func TestConfigTransferDuringPartialRollback(t *testing.T) {
	h, r, before := interruptedImport(t, 4)
	defer h.WaitForSetup()
	ctx := t.Context()
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.cronErr = errors.New("cron temporarily unavailable")
	if err := h.recoverConfigImport(ctx); err == nil || !r.plan.Enabled || r.hostname != before.Hostname || r.zone != before.Timezone {
		t.Fatal("expected only the imported reboot plan to remain", err)
	}
	r.cronErr = nil
	// 此时 OpenWrt 已可读取, 但计划和其余配置属于不同版本. 导出和预览均须等待恢复.
	blocked := func(mask int) {
		t.Helper()
		writes := r.writes
		for method, body := range map[string]string{"GET": "", "POST": backupV1} {
			w := configRequest(h, c, method, body, nil)
			if w.Code != 503 || w.Header().Get("X-Capybara-Import-Pending") != "1" ||
				w.Header().Get("Content-Disposition") != "" || w.Body.Len() != 0 || r.writes != writes {
				t.Fatalf("%s: status=%d, headers=%v, writes=%d", method, w.Code, w.Header(), r.writes)
			}
		}
		if steps, exists, err := h.db.ConfigImportStatus(ctx); err != nil || !exists || steps != mask {
			t.Fatal("reads changed import progress", steps, exists, err)
		}
	}
	blocked(1 << importPlanStep)
	if err := h.recoverConfigImport(ctx); err != nil {
		t.Fatal(err)
	}
	w := configRequest(h, c, "GET", "", nil)
	got, err := parseBackup(w.Body.Bytes())
	if w.Code != 200 || err != nil || !reflect.DeepEqual(got, before) {
		t.Fatalf("unexpected export after recovery: %d, %+v, %v", w.Code, got, err)
	}
	// 写入意图前断电也会留下记录. 清理完成后即可重新预览.
	old, err := before.system().snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.db.BeginConfigImport(ctx, old, old); err != nil {
		t.Fatal(err)
	}
	blocked(0)
	if err := h.recoverConfigImport(ctx); err != nil {
		t.Fatal(err)
	}
	previewRevision(t, h, c, backupV1)
}

func TestImportRetryWaitsForSystemDependencies(t *testing.T) {
	h, r, before := interruptedImport(t, 4)
	defer h.WaitForSetup()
	ctx := quietImportRetry(t.Context())
	h.zonePending.Store(1)
	h.rebootPending.Store(true)
	if err := h.recoverConfigImport(ctx); err == nil || !r.plan.Enabled || r.zone == before.Timezone ||
		r.hostname != before.Hostname || !reflect.DeepEqual(r.hosts, before.Hosts) {
		t.Fatal("expected only independent settings to recover", err)
	}
	checkPendingSteps(t, h, 1<<importTimezoneStep|1<<importPlanStep)
	h.zonePending.Store(0)
	if err := h.recoverConfigImport(ctx); err == nil || !r.plan.Enabled || r.zone != before.Timezone {
		t.Fatal("expected only reboot step to wait for command upgrade", err)
	}
	checkPendingSteps(t, h, 1<<importPlanStep)
	h.rebootPending.Store(false)
	if err := h.recoverConfigImport(ctx); err != nil || !r.plan.Equal(before.App.RebootPlan) {
		t.Fatal("reboot step remained after command upgrade", err)
	}
	checkPendingSteps(t, h, 0)
}

func TestImportRetryLogsAndExternalEdit(t *testing.T) {
	h, r, _ := interruptedImport(t, 4)
	defer h.WaitForSetup()
	var log bytes.Buffer
	h.logs = diagnostics.New(&log, &log)
	ctx := h.logs.Context(t.Context())
	r.cronErr = errors.New("temporary error")
	if err := h.recoverBeforeSave(ctx, 1<<importHostnameStep); err != nil || strings.Contains(log.String(), `"result":"success"`) {
		t.Fatal("single setting reported full recovery", err, log.String())
	}
	if err := h.recoverConfigImport(ctx); err == nil {
		t.Fatal("expected initial failure")
	}
	for range 3 {
		if err := h.recoverConfigImport(quietImportRetry(ctx)); err == nil {
			t.Fatal("expected retry failure")
		}
	}
	checkPendingSteps(t, h, 1<<importPlanStep)
	// 管理员在重试期间修改了剩下的计划. 冲突必须记录, 其它失败日志只保留首次.
	r.cronErr, r.plan.Time = nil, "22:05"
	if err := h.recoverConfigImport(quietImportRetry(ctx)); err != nil || r.plan.Time != "22:05" {
		t.Fatal("lost external edit", r.plan, err)
	}
	checkPendingSteps(t, h, 0)
	for _, entry := range []string{
		`"action":"system.rollback_plan","result":"failed"`, `"action":"system.rollback","result":"failed"`,
		`"action":"system.rollback_plan","result":"skipped"`, `"action":"system.rollback","result":"success"`,
	} {
		if strings.Count(log.String(), entry) != 1 {
			t.Fatal("unexpected log count", entry, log.String())
		}
	}
}
