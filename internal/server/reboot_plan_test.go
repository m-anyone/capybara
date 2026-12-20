package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"capybara/internal/store"
)

const (
	defaultPlanJSON = `{"time":"04:00","days":[1,2,3,4,5,6,7],"enabled":false}`
	enabledPlanJSON = `{"time":"23:59","days":[7,1],"enabled":true}`
)

var planBody = planChange(defaultPlanJSON, enabledPlanJSON)

func planChange(expected, next string) string {
	return strings.TrimSuffix(next, "}") + `,"expected":` + expected + "}"
}

func planRequest(h http.Handler, c *http.Cookie, method, body string, edit func(http.Header)) *httptest.ResponseRecorder {
	return settingRequest(h, c, "/api/session/reboot-plan", method, body, edit)
}

func TestRebootPlanLifecycle(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(method, body, want string) {
		t.Helper()
		got := planRequest(h, c, method, body, nil)
		if got.Code != 200 || got.Header().Get("Content-Type") != "application/json" ||
			len(got.Result().Cookies()) != 0 || strings.TrimSpace(got.Body.String()) != want {
			t.Fatalf("%s: %d %s", method, got.Code, got.Body)
		}
	}
	check("GET", "", `{"enabled":false,"time":"04:00","days":[1,2,3,4,5,6,7],"routerTime":"2026-12-18T16:05:00+08:00"}`)
	saved := `{"enabled":true,"time":"23:59","days":[1,7],"routerTime":"2026-12-18T16:05:00+08:00"}`
	check("PUT", planBody, saved)
	check("GET", "", saved)

	// 取时失败的请求应保留原计划.
	off := planChange(enabledPlanJSON, strings.Replace(enabledPlanJSON, "true", "false", 1))
	r.failure = errors.New("clock unavailable")
	if got := planRequest(h, c, "PUT", off, nil); got.Code != 503 || got.Body.Len() != 0 {
		t.Fatalf("failed write: %d %s", got.Code, got.Body)
	}
	r.failure = nil
	check("GET", "", saved)
	check("PUT", off, strings.Replace(saved, "true", "false", 1))
}

func TestRebootPlanAuthorization(t *testing.T) {
	checkSettingAuthorization(t, "/api/session/reboot-plan", planBody)
}

func TestRebootPlanValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	reject := func(body string) {
		t.Helper()
		if got := planRequest(h, c, "PUT", body, nil); got.Code != 400 || r.writes != 0 {
			t.Fatalf("request %q: %d, writes=%d", body, got.Code, r.writes)
		}
	}
	for _, body := range []string{
		"", "null", "{}", "[]", enabledPlanJSON, planBody + "{}", planBody + strings.Repeat(" ", 512),
		planChange("null", enabledPlanJSON), planChange("{}", enabledPlanJSON), planChange(defaultPlanJSON, planBody),
	} {
		reject(body)
	}
	for _, invalid := range []string{
		`{"time":"04:20","days":[1]}`, `{"enabled":true,"days":[1]}`, `{"enabled":true,"time":"04:20"}`,
		`{"enabled":null,"time":"04:20","days":[1]}`, `{"enabled":0,"time":"04:20","days":[1]}`,
		`{"enabled":true,"time":"4:20","days":[1]}`, `{"enabled":false,"time":"24:00","days":[1]}`,
		`{"enabled":true,"time":"04:20","days":[]}`, `{"enabled":true,"time":"04:20","days":[1,1]}`,
		`{"enabled":true,"time":"04:20","days":[0]}`, `{"enabled":true,"time":"04:20","days":[1.2]}`,
		`{"Enabled":true,"time":"04:20","days":[1]}`, `{"enabled":false,"enabled":true,"time":"04:20","days":[1]}`,
		`{"enabled":true,"time":"04:20","days":[1],"extra":1}`,
	} {
		reject(planChange(defaultPlanJSON, invalid))
		reject(planChange(invalid, enabledPlanJSON))
	}
}

func TestRebootPlanStaleEdit(t *testing.T) {
	r := &fakeRouter{plan: store.RebootPlan{Enabled: true, Time: "23:59", Days: []int{1, 7}}}
	h := newHandler(t, r)
	desktop := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	phone := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	paused := strings.Replace(enabledPlanJSON, "true", "false", 1)
	edited := strings.Replace(enabledPlanJSON, "23:59", "03:00", 1)
	put := func(cookie *http.Cookie, expected, target string, status, writes int) {
		t.Helper()
		w := planRequest(h, cookie, "PUT", planChange(expected, target), nil)
		if w.Code != status || r.writes != writes {
			t.Fatalf("save %s: status=%d, writes=%d, plan=%+v", target, w.Code, r.writes, r.plan)
		}
	}

	// 手机暂停后, 旧页面只改时间也会带上旧开关. 相同结果和显式核对后再次保存都可以成功.
	put(phone, enabledPlanJSON, paused, 200, 1)
	put(desktop, enabledPlanJSON, edited, 412, 1)
	if r.plan.Enabled || r.plan.Time != "23:59" {
		t.Fatalf("re-enabled paused schedule: %+v", r.plan)
	}
	put(desktop, enabledPlanJSON, paused, 200, 1)
	put(desktop, paused, edited, 200, 2)
	if !r.plan.Enabled || r.plan.Time != "03:00" {
		t.Fatalf("failed to save confirmed draft: %+v", r.plan)
	}
}

type changedAfterPlanSave struct{ *fakeRouter }

func (r changedAfterPlanSave) SetRebootPlan(ctx context.Context, expected, target store.RebootPlan) error {
	if err := r.fakeRouter.SetRebootPlan(ctx, expected, target); err != nil {
		return err
	}
	r.plan.Days = []int{3}
	return nil
}

func TestRebootPlanChangedBeforeReadback(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	h.router = changedAfterPlanSave{r}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if got := planRequest(h, c, "PUT", planBody, nil); got.Code != 412 || r.writes != 1 || r.plan.Days[0] != 3 {
		t.Fatalf("status=%d writes=%d plan=%+v", got.Code, r.writes, r.plan)
	}
}
