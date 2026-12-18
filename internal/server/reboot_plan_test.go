package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const planBody = `{"time":"23:59","days":[7,1],"enabled":true}`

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
	off := strings.Replace(planBody, "true", "false", 1)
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
	h := newHandler(t, &fakeRouter{})
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, body := range []string{
		"", "null", "{}", "[]", planBody + "{}", planBody + strings.Repeat(" ", 512),
		`{"time":"04:20","days":[1]}`, `{"enabled":true,"days":[1]}`, `{"enabled":true,"time":"04:20"}`,
		`{"enabled":null,"time":"04:20","days":[1]}`, `{"enabled":0,"time":"04:20","days":[1]}`,
		`{"enabled":true,"time":"4:20","days":[1]}`, `{"enabled":false,"time":"24:00","days":[1]}`,
		`{"enabled":true,"time":"04:20","days":[]}`, `{"enabled":true,"time":"04:20","days":[1,1]}`,
		`{"enabled":true,"time":"04:20","days":[0]}`, `{"enabled":true,"time":"04:20","days":[1.2]}`,
		`{"Enabled":true,"time":"04:20","days":[1]}`, `{"enabled":false,"enabled":true,"time":"04:20","days":[1]}`,
		`{"enabled":true,"time":"04:20","days":[1],"extra":1}`,
	} {
		if got := planRequest(h, c, "PUT", body, nil); got.Code != 400 {
			t.Fatalf("request %q: %d", body, got.Code)
		}
	}
}
