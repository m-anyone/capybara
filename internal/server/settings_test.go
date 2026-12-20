package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func settingRequest(h http.Handler, c *http.Cookie, path, method, body string, edit func(http.Header)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if method == "PUT" {
		req.Header.Set("Origin", "http://example.com")
		req.Header.Set("X-Capybara-Request", "1")
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if edit != nil {
		edit(req.Header)
	}
	if c != nil {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// 旧版客户端访问已移除的配置传输接口时统一返回 404.
func TestRemovedConfigEndpoint(t *testing.T) {
	router := &fakeRouter{}
	h := newHandler(t, router)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, method := range []string{"GET", "POST", "PUT"} {
		w := settingRequest(h, c, sessionPath+"/config", method, "", archiveHeaders)
		if w.Code != http.StatusNotFound || router.writes != 0 {
			t.Fatalf("%s: status=%d, writes=%d", method, w.Code, router.writes)
		}
	}
}

func checkSettingAuthorization(t *testing.T, path, body string) {
	t.Helper()
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		method string
		cookie *http.Cookie
		edit   func(http.Header)
		want   int
	}{
		{"POST", c, nil, 405}, {"DELETE", c, nil, 405},
		{"GET", nil, nil, 401}, {"PUT", nil, nil, 401},
		{"PUT", c, func(h http.Header) { h.Del("X-Capybara-Request") }, 403},
		{"PUT", c, func(h http.Header) { h.Set("Origin", "http://other.invalid") }, 403},
		{"PUT", c, func(h http.Header) { h.Set("Content-Type", "text/plain") }, 415},
	} {
		got := settingRequest(h, tc.cookie, path, tc.method, body, tc.edit)
		if got.Code != tc.want || r.writes != 0 {
			t.Fatalf("%s: %d, want %d, writes=%d", tc.method, got.Code, tc.want, r.writes)
		}
	}
	r.version[0]++
	if got := settingRequest(h, c, path, "PUT", body, nil); got.Code != 401 || r.writes != 0 {
		t.Fatal("stale credentials accepted")
	}
}
