package server

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

// 经过完整 HTTP 处理链捕获写期限, 同时验证日志包装器支持 ResponseController.
type planDeadlineWriter struct {
	http.ResponseWriter
	deadline time.Time
}

func (w *planDeadlineWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

func TestRebootPlanWriteDeadline(t *testing.T) {
	router := &fakeRouter{}
	h := newHandler(t, router)
	cookie := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(method, body string, session *http.Cookie, status int, extend bool) {
		t.Helper()
		var writer planDeadlineWriter
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writer.ResponseWriter = w
			h.ServeHTTP(&writer, r)
		})
		earliest := time.Now().Add(45 * time.Second)
		res := planRequest(handler, session, method, body, nil)
		latest := time.Now().Add(45 * time.Second)
		if res.Code != status {
			t.Fatalf("%s: status=%d, want %d", method, res.Code, status)
		}
		if extend {
			if writer.deadline.Before(earliest) || writer.deadline.After(latest) {
				t.Fatalf("%s: deadline=%v, want [%v, %v]", method, writer.deadline, earliest, latest)
			}
		} else if !writer.deadline.IsZero() {
			t.Fatalf("%s: unexpected deadline %v", method, writer.deadline)
		}
	}
	check("GET", "", cookie, 200, false)
	check("PUT", planBody, nil, 401, false)
	check("PUT", `{"enabled":true,"time":"25:00","days":[1]}`, cookie, 400, false)
	check("PUT", planBody, cookie, 200, true)

	// 取时是校验后的第一次系统调用, 即使此处失败也应已延长响应期限.
	router.failure = errors.New("clock unavailable")
	check("PUT", planBody, cookie, 503, true)
}
