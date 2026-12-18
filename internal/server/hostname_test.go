package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

const newName = `{"hostname":"capybara-2"}`

func putHostname(h http.Handler, c *http.Cookie, body string, edit func(http.Header)) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PUT", "/api/session/hostname", strings.NewReader(body))
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("X-Capybara-Request", "1")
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

func TestHostnameUpdate(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	res := putHostname(h, c, newName, nil)
	if res.Code != 200 || r.writes != 1 || r.reads != 2 || r.hostname != "capybara-2" {
		t.Fatalf("update: %d, router: %+v", res.Code, r)
	}
	// 修改前签发的 Cookie 继续有效, PUT 返回的状态与后续 GET 一致.
	if c.Path != "/api/session" || len(res.Result().Cookies()) != 0 ||
		res.Body.String() != request(h, "GET", "", c, "").Body.String() ||
		!strings.Contains(res.Body.String(), `"hostname":"capybara-2"`) {
		t.Fatalf("unexpected session: %s", res.Body)
	}
	r.writeErr = openwrt.ErrInvalidHostname
	if got := putHostname(h, c, newName, nil); got.Code != 400 {
		t.Fatal(got.Code)
	}
	r.writeErr = errors.New("save failed")
	if got := putHostname(h, c, newName, nil); got.Code != 503 || got.Body.Len() != 0 {
		t.Fatalf("write failure: %d %s", got.Code, got.Body)
	}
	r.writeErr, r.failure = nil, errors.New("status failed")
	if got := putHostname(h, c, newName, nil); got.Code != 503 {
		t.Fatal(got.Code)
	}
}

func TestHostnameAuthorization(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		cookie *http.Cookie
		edit   func(http.Header)
		want   int
	}{
		{nil, nil, 401},
		{&http.Cookie{Name: c.Name, Value: "forged"}, nil, 401},
		{c, func(h http.Header) { h.Del("X-Capybara-Request") }, 403},
		{c, func(h http.Header) { h.Set("Origin", "http://other.invalid") }, 403},
		{c, func(h http.Header) { h.Set("Content-Type", "text/plain") }, 415},
	} {
		if got := putHostname(h, tc.cookie, newName, tc.edit); got.Code != tc.want || r.writes != 0 {
			t.Fatalf("got %d, want %d, writes %d", got.Code, tc.want, r.writes)
		}
	}
	r.accountErr = errors.New("account unavailable")
	if got := putHostname(h, c, newName, nil); got.Code != 503 || r.writes != 0 {
		t.Fatal("update attempted while account unavailable")
	}
	r.accountErr = nil
	r.version[0]++
	if got := putHostname(h, c, newName, nil); got.Code != 401 || r.writes != 0 {
		t.Fatal("stale credentials accepted")
	}
}

func TestHostnameValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, body := range []string{
		"", "null", "{}", `{"hostname":1}`, `{"hostname":""}`, `{"Hostname":"router"}`,
		`{"hostname":"a","hostname":"b"}`, `{"hostname":"a","extra":true}`, newName + "{}",
		`{"hostname":"-name"}`, `{"hostname":"name-"}`, `{"hostname":"a.b"}`, `{"hostname":"路由器"}`,
		`{"hostname":"` + strings.Repeat("a", 64) + `"}`, newName + strings.Repeat(" ", 512),
	} {
		if got := putHostname(h, c, body, nil); got.Code != 400 || r.writes != 0 {
			t.Fatalf("%q: %d, writes %d", body, got.Code, r.writes)
		}
	}
}
