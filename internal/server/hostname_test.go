package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

const hostnamePath = "/api/session/hostname"
const newName = `{"hostname":"capybara-2","expectedHostname":"test-router","expectedConfigured":"test-router"}`

func putHostname(h http.Handler, c *http.Cookie, body string, edit func(http.Header)) *httptest.ResponseRecorder {
	return settingRequest(h, c, hostnamePath, "PUT", body, edit)
}

func TestHostnameUpdate(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	var writer planDeadlineWriter
	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		writer.ResponseWriter = w
		h.ServeHTTP(&writer, req)
	})
	earliest := time.Now().Add(30 * time.Second)
	res := putHostname(handler, c, newName, nil)
	if writer.deadline.Before(earliest) || writer.deadline.After(time.Now().Add(30*time.Second)) {
		t.Fatalf("save deadline: %v", writer.deadline)
	}
	if res.Code != 200 || r.writes != 1 || r.reads != 2 || r.hostname != "capybara-2" {
		t.Fatalf("update: %d, router: %+v", res.Code, r)
	}
	// 修改前签发的 Cookie 继续有效, PUT 返回的状态与后续 GET 一致.
	if c.Path != "/api/session" || len(res.Result().Cookies()) != 0 ||
		res.Body.String() != request(h, "GET", "", c, "").Body.String() ||
		!strings.Contains(res.Body.String(), `"hostname":"capybara-2"`) {
		t.Fatalf("unexpected session: %s", res.Body)
	}
	if got := putHostname(h, c, newName, nil); got.Code != 200 || r.writes != 1 {
		t.Fatalf("retry: HTTP %d, writes=%d", got.Code, r.writes)
	}
}

func TestHostnameSnapshot(t *testing.T) {
	configured := ""
	r := &fakeRouter{hostname: "router.lan", configuredHostname: &configured}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	res := settingRequest(h, c, hostnamePath, "GET", "", nil)
	if res.Code != 200 || res.Header().Get("Content-Type") != "application/json" ||
		strings.TrimSpace(res.Body.String()) != `{"hostname":"router.lan","configured":""}` {
		t.Fatalf("snapshot: %d %s", res.Code, res.Body)
	}
	// 页面只看运行名称时无法发现别处对持久配置的修改.
	const change = `{"hostname":"new","expectedHostname":"router.lan","expectedConfigured":""}`
	configured = "external"
	if got := putHostname(h, c, change, nil); got.Code != 412 || r.writes != 0 {
		t.Fatalf("changed UCI: %d, writes=%d", got.Code, r.writes)
	}
	configured = ""
	if got := putHostname(h, c, change, nil); got.Code != 200 || r.writes != 1 {
		t.Fatalf("empty configured name: %d, writes=%d", got.Code, r.writes)
	}
}

func TestHostnameFailures(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		err  error
		want int
	}{
		{openwrt.ErrInvalidHostname, 400},
		{openwrt.ErrHostnameChanged, 412},
		{openwrt.ErrHostnamePending, 423},
		{openwrt.ErrHostnameUnconfirmed, 409},
		{errors.New("save failed"), 503},
	} {
		r.writeErr = fmt.Errorf("wrapped: %w", tc.err)
		if got := putHostname(h, c, newName, nil); got.Code != tc.want || got.Body.Len() != 0 {
			t.Fatalf("%v: %d %s", tc.err, got.Code, got.Body)
		}
	}
	r.writeErr, r.failure = nil, errors.New("status failed")
	if got := settingRequest(h, c, hostnamePath, "GET", "", nil); got.Code != 503 || got.Body.Len() != 0 {
		t.Fatalf("snapshot failure: %d %s", got.Code, got.Body)
	}
	if got := putHostname(h, c, newName, nil); got.Code != 409 || got.Body.Len() != 0 || r.hostname != "capybara-2" {
		t.Fatalf("status failure after save: %d %s", got.Code, got.Body)
	}
}

type hostnameChangedAfterSave struct{ *fakeRouter }

func (r hostnameChangedAfterSave) SetHostname(ctx context.Context, expected openwrt.HostnameState, name string) error {
	if err := r.fakeRouter.SetHostname(ctx, expected, name); err != nil {
		return err
	}
	r.hostname = "external"
	return nil
}

func TestHostnameConflictAfterSave(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	h.router = hostnameChangedAfterSave{r}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if got := putHostname(h, c, newName, nil); got.Code != 412 || got.Body.Len() != 0 || r.hostname != "external" {
		t.Fatalf("changed before confirmation: %d %s", got.Code, got.Body)
	}
}

func TestHostnameAuthorization(t *testing.T) {
	checkSettingAuthorization(t, hostnamePath, newName)
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, method := range []string{"GET", "PUT"} {
		forged := &http.Cookie{Name: c.Name, Value: "forged"}
		if got := settingRequest(h, forged, hostnamePath, method, newName, nil); got.Code != 401 {
			t.Fatalf("%s forged cookie: %d", method, got.Code)
		}
		cross := func(header http.Header) { header.Set("Origin", "http://other.invalid") }
		if got := settingRequest(h, c, hostnamePath, method, newName, cross); got.Code != 403 {
			t.Fatalf("%s cross origin: %d", method, got.Code)
		}
	}
	r.accountErr = errors.New("account unavailable")
	if got := putHostname(h, c, newName, nil); got.Code != 503 || r.writes != 0 {
		t.Fatal("update attempted while account unavailable")
	}
	r.accountErr = nil
	r.version[0]++
	if got := settingRequest(h, c, hostnamePath, "GET", "", nil); got.Code != 401 {
		t.Fatal("snapshot returned with stale credentials")
	}
}

func TestHostnameValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	invalid := []string{
		"", "null", "{}", `{"hostname":"router"}`, newName + "{}", newName + strings.Repeat(" ", 4096),
		`{"hostname":"router","expectedHostname":"test-router"}`,
		`{"hostname":"router","expectedConfigured":"test-router"}`,
		strings.Replace(newName, `"hostname"`, `"Hostname"`, 1),
		strings.Replace(newName, "{", `{"extra":true,`, 1),
		strings.Replace(newName, `"expectedHostname":"test-router"`, `"expectedHostname":""`, 1),
		strings.Replace(newName, `"expectedConfigured":"test-router"`, `"expectedConfigured":"a\nb"`, 1),
	}
	for _, name := range []string{"", "-name", "name-", "a.b", "路由器", strings.Repeat("a", 64)} {
		invalid = append(invalid, strings.Replace(newName, "capybara-2", name, 1))
	}
	for key, orig := range map[string]string{"hostname": "capybara-2", "expectedHostname": "test-router", "expectedConfigured": "test-router"} {
		prefix := fmt.Sprintf("%q:", key)
		invalid = append(invalid, strings.Replace(newName, "{", "{"+prefix+`"duplicate",`, 1))
		for _, value := range []string{"null", "1", "true"} {
			invalid = append(invalid, strings.Replace(newName, prefix+`"`+orig+`"`, prefix+value, 1))
		}
	}
	for _, body := range invalid {
		if got := putHostname(h, c, body, nil); got.Code != 400 || r.writes != 0 {
			t.Fatalf("%.120q: %d, writes %d", body, got.Code, r.writes)
		}
	}
}
