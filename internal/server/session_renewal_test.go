package server

import (
	"context"
	"database/sql"
	"net/http"
	"path/filepath"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"capybara/internal/diagnostics"
)

func blockedRenewal(t *testing.T, r *fakeRouter) (*api, *http.Cookie, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data", "capybara.db")
	h := New(r, fstest.MapFS{}, openDatabase(t, path)).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	// 只让续期写入失败, 仍可读取会话并执行退出登录.
	if _, err := conn.Exec(`CREATE TRIGGER block_renewal BEFORE UPDATE OF last_access_at ON sessions
		BEGIN SELECT RAISE(ABORT, 'storage full'); END`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Minute)
	if w := request(h, "GET", "", c, ""); w.Code != 200 || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("status during renewal failure: HTTP %d, cookies=%d", w.Code, len(w.Result().Cookies()))
	}
	return h, c, conn
}

func TestSessionRenewalRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{}
		h, c, conn := blockedRenewal(t, r)
		h.readLogs = func(context.Context) ([]diagnostics.Entry, error) { return nil, nil }
		if w := settingRequest(h, c, logsPath, "GET", "", nil); w.Code != 200 || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("logs during renewal failure: HTTP %d, cookies=%d", w.Code, len(w.Result().Cookies()))
		}
		if w := putHostname(h, c, newName, nil); w.Code != 503 || r.writes != 0 || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("update during renewal failure: HTTP %d, writes=%d", w.Code, r.writes)
		}

		if _, err := conn.Exec("DROP TRIGGER block_renewal"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		if w := request(h, "GET", "", c, ""); w.Code != 200 || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("status during backoff: HTTP %d, cookies=%d", w.Code, len(w.Result().Cookies()))
		}
		time.Sleep(time.Second)
		if w := request(h, "GET", "", c, ""); w.Code != 200 || !hasRenewedSession(w, c) {
			t.Fatalf("renewal after recovery: HTTP %d", w.Code)
		}
		if w := putHostname(h, c, newName, nil); w.Code != 200 || r.writes != 1 {
			t.Fatalf("update after recovery: HTTP %d, writes=%d", w.Code, r.writes)
		}
	})
}

// 模拟首次核对密码版本后, SQLite 等待写入期间 root 密码发生变化.
type changingRoot struct{ *fakeRouter }

func (r changingRoot) AccountVersion() ([32]byte, error) {
	before := r.version
	r.version[0]++
	return before, nil
}

func TestSessionRenewalValidation(t *testing.T) {
	for _, cause := range []string{"expiry", "password", "password-during-write", "logout", "database"} {
		t.Run(cause, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &fakeRouter{}
				h, c, _ := blockedRenewal(t, r)
				want := 401
				switch cause {
				case "expiry":
					// 到期前一秒仍能查询, 原到期时刻按时失效.
					time.Sleep(time.Duration(c.MaxAge)*time.Second - 5*time.Minute - time.Second)
					if w := request(h, "GET", "", c, ""); w.Code != 200 || w.Header().Get("Set-Cookie") != "" {
						t.Fatalf("before expiry: HTTP %d", w.Code)
					}
					time.Sleep(time.Second)
				case "password":
					r.version[0]++
				case "password-during-write":
					time.Sleep(5 * time.Second)
					h.router = changingRoot{r}
				case "logout":
					if w := request(h, "DELETE", "", c, "http://example.com"); w.Code != 204 {
						t.Fatalf("logout: HTTP %d", w.Code)
					}
				case "database":
					if err := h.db.Close(); err != nil {
						t.Fatal(err)
					}
					want = 503
				}
				if w := request(h, "GET", "", c, ""); w.Code != want || hasRenewedSession(w, c) {
					t.Fatalf("session validation: HTTP %d, want %d", w.Code, want)
				}
			})
		})
	}
}

func TestSessionRenewalAfterLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRouter{}
		h, old, conn := blockedRenewal(t, r)
		if _, err := conn.Exec("DROP TRIGGER block_renewal"); err != nil {
			t.Fatal(err)
		}
		// 恢复后主动登录, 新会话立即可用, 被替换的会话失效.
		w := request(h, "POST", valid, old, "http://example.com")
		if w.Code != 200 || len(w.Result().Cookies()) != 1 {
			t.Fatalf("login after recovery: HTTP %d", w.Code)
		}
		if got := putHostname(h, w.Result().Cookies()[0], newName, nil); got.Code != 200 || r.writes != 1 {
			t.Fatalf("update after login: HTTP %d, writes=%d", got.Code, r.writes)
		}
		if got := request(h, "GET", "", old, ""); got.Code != 401 {
			t.Fatalf("old session: HTTP %d", got.Code)
		}
	})
}
