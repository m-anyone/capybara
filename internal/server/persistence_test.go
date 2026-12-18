package server

import (
	"net/http"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"capybara/internal/store"
)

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
	if got := request(h, "GET", "", c, ""); got.Code != 200 || r.calls != 0 || r.reads != 1 || len(got.Result().Cookies()) != 0 {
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
	if err := db.SetSettings(t.Context(), store.Settings{SessionTTL: time.Hour, MaxSessions: 1}); err != nil {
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
