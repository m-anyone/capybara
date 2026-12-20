package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"capybara/internal/store"
)

func hasRenewedSession(w *httptest.ResponseRecorder, c *http.Cookie) bool {
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		return false
	}
	got := cookies[0]
	return got.Name == c.Name && got.Value == c.Value && got.MaxAge == c.MaxAge &&
		got.Path == c.Path && got.HttpOnly && got.SameSite == http.SameSiteStrictMode && got.Secure == c.Secure
}

func TestIdleSessions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{}
		h := newHandler(t, r)
		login := func() *http.Cookie {
			return request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		}
		desktop, phone := login(), login()
		// 手机的登录保持空闲, 电脑通过普通状态查询和设置页分别续期.
		time.Sleep(71 * time.Hour)
		if w := request(h, "GET", "", desktop, ""); w.Code != 200 || !hasRenewedSession(w, desktop) {
			t.Fatalf("status renewal: %d", w.Code)
		}
		time.Sleep(time.Hour)
		if w := request(h, "GET", "", phone, ""); w.Code != 401 || w.Result().Cookies()[0].MaxAge >= 0 {
			t.Fatal("inactive phone should expire independently")
		}
		if w := settingRequest(h, desktop, hostnamePath, "GET", "", nil); w.Code != 200 || !hasRenewedSession(w, desktop) {
			t.Fatalf("settings renewal: %d", w.Code)
		}
		time.Sleep(72 * time.Hour)
		if w := request(h, "GET", "", desktop, ""); w.Code != 401 {
			t.Fatalf("expired session: %d", w.Code)
		}
	})
}

func TestLoginAfterPasswordChangeWithOfflineSessions(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	for i := range 64 {
		if w := request(h, "POST", valid, nil, "http://example.com"); w.Code != 200 {
			t.Fatalf("login %d: %d", i, w.Code)
		}
	}
	r.version[0]++
	if w := request(h, "POST", valid, nil, "http://example.com"); w.Code != 200 {
		t.Fatalf("new account version: %d", w.Code)
	}
}

// 用同一个磁盘文件创建全新的服务实例, 模拟跨部署恢复和退出.
func TestRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db := openDatabase(t, path)
	h := New(&fakeRouter{}, fstest.MapFS{}, db)
	login := request(h, "POST", valid, nil, "http://example.com")
	c := login.Result().Cookies()[0]
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	r := &fakeRouter{}
	db = openDatabase(t, path)
	h = New(r, fstest.MapFS{}, db)
	if got := request(h, "GET", "", c, ""); got.Code != 200 || r.calls != 0 || r.reads != 1 || !hasRenewedSession(got, c) {
		t.Fatalf("restore: %d", got.Code)
	}
	if got := request(h, "DELETE", "", c, "http://example.com"); got.Code != 204 {
		t.Fatal(got.Code)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	h = New(r, fstest.MapFS{}, openDatabase(t, path))
	if got := request(h, "GET", "", c, ""); got.Code != 401 || r.reads != 1 {
		t.Fatal("session survived logout")
	}
}

func TestRevokeOnPasswordChange(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	forged := &http.Cookie{Name: c.Name, Value: c.Value + "1"}
	if got := request(h, "GET", "", forged, ""); got.Code != 401 {
		t.Fatal("accepted forged cookie")
	}
	r.version[0]++
	if got := request(h, "GET", "", c, ""); got.Code != 401 || got.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatal("changed password")
	}
	r.version[0]--
	if got := request(h, "GET", "", c, ""); got.Code != 401 || r.reads != 1 {
		t.Fatal("revoked session restored")
	}
}

func TestCustomTTLAndStorageFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	db := openDatabase(t, path)
	h := New(&fakeRouter{}, fstest.MapFS{}, db)
	// 运行中的服务在下次登录时采用新配置.
	if err := db.SetSettings(t.Context(), store.Settings{SessionTTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if c.MaxAge != 3600 {
		t.Fatalf("cookie TTL: %d", c.MaxAge)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "POST", "DELETE"} {
		got := request(h, method, valid, c, "http://example.com")
		if got.Code != 503 || len(got.Result().Cookies()) != 0 {
			t.Fatalf("%s, database failure: %d", method, got.Code)
		}
	}
}
