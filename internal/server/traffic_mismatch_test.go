package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

// 仅流量服务的运行配置发生变化. 设备列表和限速继续使用各自的系统接口.
type mismatchRouter struct {
	*fakeRouter
	issue error
}

func (r *mismatchRouter) TrafficDaily(ctx context.Context) (bool, error) {
	if r.issue != nil {
		return false, r.issue
	}
	return r.fakeRouter.TrafficDaily(ctx)
}

func TestTrafficMismatchRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &mismatchRouter{&fakeRouter{}, fmt.Errorf("private path: %w", openwrt.ErrNLBWMismatch)}
		r.setupTraffic = func(context.Context) error {
			r.issue = nil
			return nil
		}
		h := newHandler(t, r.fakeRouter).(*api)
		defer h.WaitForSetup()
		h.router = r
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		var logs bytes.Buffer
		h.logs = diagnostics.New(&logs, &logs)
		var first string
		for i := range 3 {
			w := settingRequest(h, c, trafficPath+trafficQuery, "GET", "", nil)
			if w.Code != http.StatusPreconditionFailed || w.Body.Len() != 0 {
				t.Fatalf("traffic: HTTP %d %s", w.Code, w.Body)
			}
			if i == 0 {
				first = w.Header().Get("X-Request-ID")
			} else if first == "" || w.Header().Get("X-Log-Request-ID") != first {
				t.Fatal("missing link to first failure")
			}
		}
		if strings.Count(logs.String(), `"reason":"traffic_mismatch"`) != 1 || strings.Contains(logs.String(), "private") {
			t.Fatal(logs.String())
		}
		for _, path := range []string{devicesPath, limitsPath} {
			if w := settingRequest(h, c, path, "GET", "", nil); w.Code != http.StatusOK {
				t.Fatalf("%s: HTTP %d", path, w.Code)
			}
		}
		// 轮询只报告故障, 点击修复后才按已有授权流程同步配置.
		checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "idle", "")
		checkSetup(t, setupRequest(h, c, "POST", `{"expected":"mismatch"}`, nil), 202, "running", "")
		synctest.Wait()
		checkSetup(t, setupRequest(h, c, "GET", "", nil), 200, "success", "")
		if got := readDeviceTraffic(t, h, c); got.Totals[0].Upload != 12 {
			t.Fatal(got)
		}
		if !strings.Contains(logs.String(), `"action":"traffic.read","result":"recovered"`) || !strings.Contains(logs.String(), `"count":3`) {
			t.Fatal(logs.String())
		}
		if w := resetRequest(h, c, resetBody, nil); w.Code != http.StatusNoContent {
			t.Fatal(w.Code)
		}
	})
}

func TestTrafficMismatchClassification(t *testing.T) {
	// 仅识别 nlbwmon 返回的明确错误. 其它接口的 412 仍表示配置冲突.
	if got := trafficErrorStatus(errors.New(openwrt.ErrNLBWMismatch.Error())); got != http.StatusServiceUnavailable {
		t.Fatal(got)
	}
	if got := failureReason("system.hostname", http.StatusPreconditionFailed); got != "conflict" {
		t.Fatal(got)
	}
}
