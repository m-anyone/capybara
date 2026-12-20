package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

const logsPath = sessionPath + "/logs"

func TestLogsAccess(t *testing.T) {
	checkSettingAuthorization(t, logsPath, `{"debug":true,"expectedDebugUntil":null}`)
	a := newHandler(t, &fakeRouter{}).(*api)
	var output bytes.Buffer
	a.logs = diagnostics.New(&output, &output)
	read := 0
	a.readLogs = func(context.Context) ([]diagnostics.Entry, error) {
		read++
		return []diagnostics.Entry{}, nil
	}
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	cross := func(h http.Header) { h.Set("Origin", "http://another.invalid") }
	if settingRequest(a, c, logsPath, "GET", "", cross).Code != 403 || settingRequest(a, c, logsPath+"?q=secret", "GET", "", nil).Code != 400 || read != 0 {
		t.Fatal("unexpected log access")
	}
	for _, body := range []string{
		`{}`, `{"debug":true}`, `{"debug":"yes","expectedDebugUntil":null}`, `{"debug":null,"expectedDebugUntil":null}`,
		`{"debug":true,"debug":false,"expectedDebugUntil":null}`, `{"debug":true,"duration":900,"expectedDebugUntil":null}`,
		`{"debug":true,"expectedDebugUntil":null,"expectedDebugUntil":null}`, `{"debug":true,"expectedDebugUntil":1}`,
		`{"debug":true,"expectedDebugUntil":"2026-02-30T00:00:00Z"}`, `{"debug":true,"expectedDebugUntil":""}`,
	} {
		if got := settingRequest(a, c, logsPath, "PUT", body, nil); got.Code != 400 {
			t.Fatalf("invalid setting accepted: %d", got.Code)
		}
	}
	if _, until := a.logs.Status(); until != nil {
		t.Fatal("debug enabled by invalid request")
	}
	var expected *time.Time
	for _, enabled := range []bool{true, false} {
		data, _ := json.Marshal(map[string]any{"debug": enabled, "expectedDebugUntil": expected})
		w := settingRequest(a, c, logsPath, "PUT", string(data), nil)
		var state logState
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil || state.ServerTime.IsZero() || (state.DebugUntil != nil) != enabled {
			t.Fatal("unexpected debug state")
		}
		if enabled && (state.DebugUntil.Sub(state.ServerTime) > 30*time.Minute || state.DebugUntil.Sub(state.ServerTime) < 29*time.Minute) {
			t.Fatal("invalid timeout")
		}
		expected = state.DebugUntil
		output.Reset()
		view := settingRequest(a, c, logsPath, "GET", "", nil)
		if view.Code != 200 || view.Header().Get("Cache-Control") != "no-store" || !strings.Contains(view.Body.String(), `"entries":[]`) || output.Len() != 0 {
			t.Fatal("log polling fed back into the log stream")
		}
	}
	a.readLogs = func(context.Context) ([]diagnostics.Entry, error) { return nil, errors.New("private log contents") }
	if got := settingRequest(a, c, logsPath, "GET", "", nil); got.Code != 503 || got.Body.Len() != 0 || strings.Contains(output.String(), "private") {
		t.Fatal("unsafe logread failure")
	}
	if got := request(a, "GET", "", c, ""); got.Code != 200 {
		t.Fatal("logread failure affected normal requests")
	}
}

func TestLogsDebugConflict(t *testing.T) {
	a := newHandler(t, &fakeRouter{}).(*api)
	var output bytes.Buffer
	a.logs = diagnostics.New(&output, &output)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	save := func(expected *time.Time, enabled bool, status int) *time.Time {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"debug": enabled, "expectedDebugUntil": expected})
		w := settingRequest(a, c, logsPath, "PUT", string(body), nil)
		if w.Code != status {
			t.Fatalf("debug=%t, expected=%v: HTTP %d", enabled, expected, w.Code)
		}
		if status == 412 {
			if w.Body.Len() != 0 || failureReason("service.debug_off", w.Code) != "conflict" {
				t.Fatal("invalid conflict response")
			}
			return nil
		}
		var state logState
		if json.Unmarshal(w.Body.Bytes(), &state) != nil || (state.DebugUntil != nil) != enabled {
			t.Fatal("invalid debug state")
		}
		return state.DebugUntil
	}
	until := save(nil, true, 200)
	if duplicate := save(nil, true, 200); !duplicate.Equal(*until) {
		t.Fatal("repeated enable extended debug time")
	}
	stale := until.Add(-time.Nanosecond)
	save(&stale, false, 412)
	save(nil, false, 412)
	if _, current := a.logs.Status(); current == nil || !current.Equal(*until) || strings.Contains(output.String(), stale.Format(time.RFC3339Nano)) {
		t.Fatal("stale request changed debug state or logged private input")
	}
	save(until, false, 200)
	save(until, false, 200)
}

func TestAuditSensitiveFieldsAndRequestID(t *testing.T) {
	r := &fakeRouter{}
	a := newHandler(t, r).(*api)
	var output bytes.Buffer
	a.logs = diagnostics.New(&output, &output)
	a.logs.SetDebug(nil, true)
	res := request(a, "POST", valid, nil, "http://example.com")
	c := res.Result().Cookies()[0]
	loginID := res.Header().Get("X-Request-ID")
	if len(loginID) != 16 || !strings.Contains(output.String(), loginID) {
		t.Fatal("missing login request id")
	}
	for _, tc := range []struct{ method, body, action string }{
		{"POST", wifiAdd, "wifi.add"}, {"PATCH", wifiEdit, "wifi.edit"}, {"PATCH", wifiDisable, "wifi.disable"},
		{"PATCH", wifiUpdateBody, "wifi.edit"},
		{"PATCH", wifiBands, "wifi.bands"}, {"PUT", wifiToggle, "wifi.access"}, {"DELETE", wifiRemove, "wifi.delete"},
	} {
		output.Reset()
		w := wifiRequest(a, c, tc.method, tc.body, func(h http.Header) { h.Set("X-Request-ID", "private-incoming") })
		id := w.Header().Get("X-Request-ID")
		var e diagnostics.Entry
		if len(id) != 16 || id == loginID || json.Unmarshal(output.Bytes(), &e) != nil || e.RequestID != id || e.Action != tc.action || e.Result != "success" || e.Status != 200 {
			t.Fatalf("unexpected event for %s", tc.action)
		}
		for _, secret := range []string{"private-", c.Value, "书房", "楼上", "example-", "default_radio0"} {
			if strings.Contains(output.String(), secret) {
				t.Fatal("sensitive field in event")
			}
		}
	}
	output.Reset()
	r.writeErr = openwrt.ErrWiFiRollback
	failed := wifiRequest(a, c, "PATCH", wifiEdit, nil)
	if failed.Code != 500 || !strings.Contains(output.String(), failed.Header().Get("X-Request-ID")) || !strings.Contains(output.String(), `"level":"ERROR"`) || !strings.Contains(output.String(), `"reason":"rollback"`) {
		t.Fatal("missing rollback error")
	}
	request(a, "POST", `{"password":"private-secret"}`, nil, "http://example.com")
	settingRequest(a, c, sessionPath+"/private-route?mac=private-device", "GET", "", nil)
	if strings.Contains(output.String(), "private-") || !strings.Contains(output.String(), "auth.login") {
		t.Fatal("login or route metadata leaked")
	}
}

func TestPollRecoveryAndSlowRequests(t *testing.T) {
	r := &fakeRouter{}
	a := newHandler(t, r).(*api)
	var output bytes.Buffer
	a.logs = diagnostics.New(&output, &output)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	output.Reset()
	request(a, "GET", "", c, "")
	if output.Len() != 0 {
		t.Fatal("routine poll logged at INFO")
	}
	r.failure = errors.New("private failure")
	var first string
	for i := range 4 {
		res := request(a, "GET", "", c, "").Result()
		id := res.Header.Get("X-Request-ID")
		if i == 0 {
			first = id
			if id == "" || !strings.Contains(output.String(), id) {
				t.Fatal("missing first failure id")
			}
		} else if id == first || res.Header.Get("X-Log-Request-ID") != first {
			t.Fatal("missing link to original failure")
		}
	}
	r.failure = nil
	request(a, "GET", "", c, "")
	if strings.Count(output.String(), "\n") != 2 || !strings.Contains(output.String(), `"result":"recovered"`) || !strings.Contains(output.String(), `"count":4`) || strings.Contains(output.String(), "private") {
		t.Fatal("expected failure summary and recovery")
	}
	now := time.Now()
	var g repeats
	g.record("devices.list", 503, now, "first")
	g.record("devices.list", 503, now.Add(time.Second), "second")
	if id, n := g.record("devices.list", 503, now.Add(time.Minute), "summary"); id != "summary" || n != 2 {
		t.Fatal("invalid failure summary")
	}
	output.Reset()
	a.record(a.logs.Context(t.Context()), httptest.NewRequest("GET", sessionPath, nil), &auditResponse{action: "system.status", status: 200}, now.Add(-3*time.Second))
	if !strings.Contains(output.String(), `"result":"slow"`) {
		t.Fatal("missing slow request")
	}
}

func TestSetupLogsKeepOriginalRequest(t *testing.T) {
	var id string
	r := &fakeRouter{setupTraffic: func(ctx context.Context) error { id = diagnostics.RequestID(ctx); return openwrt.ErrPackageInstall }}
	a := newHandler(t, r).(*api)
	var out, errs bytes.Buffer
	a.logs = diagnostics.New(&out, &errs)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	w := setupRequest(a, c, "POST", setupBody, nil)
	a.WaitForSetup()
	report := setupRequest(a, c, "GET", "", nil)
	var status setupStatus
	if id == "" || id != w.Header().Get("X-Request-ID") || json.Unmarshal(report.Body.Bytes(), &status) != nil || status.RequestID != id || !strings.Contains(errs.String(), id) || !strings.Contains(out.String(), id) {
		t.Fatal("setup task lost its request id")
	}
}

func TestPanicReportsOnlyRequestIDAndAction(t *testing.T) {
	var output bytes.Buffer
	a := &api{logs: diagnostics.New(&output, &output)}
	w := httptest.NewRecorder()
	a.observe(w, httptest.NewRequest("GET", sessionPath, nil), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("private-secret")
	}))
	var event diagnostics.Entry
	if w.Code != 500 || w.Body.Len() != 0 || json.Unmarshal(output.Bytes(), &event) != nil ||
		event.Action != "http.panic" || event.RequestID == "" || event.RequestID != w.Header().Get("X-Request-ID") ||
		strings.Contains(output.String(), "private-secret") {
		t.Fatal("unsafe panic response or event")
	}
}
