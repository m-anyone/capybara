package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func speedRequest(c *http.Cookie, method, query string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, "/api/session/speed?"+query, body)
	r.Header.Set("X-Capybara-Request", "1")
	r.Header.Set("Origin", "http://example.com")
	r.Header.Set("Accept-Encoding", "gzip, br")
	if method == "POST" {
		r.Header.Set("Content-Type", "application/octet-stream")
	}
	if c != nil {
		r.AddCookie(c)
	}
	return r
}

func runSpeed(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestSpeedAuthorization(t *testing.T) {
	router := &fakeRouter{}
	h := newHandler(t, router)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, method := range []string{"GET", "POST"} {
		for _, tc := range []struct {
			cookie *http.Cookie
			edit   func(http.Header)
			want   int
		}{
			{nil, nil, 401},
			{c, func(h http.Header) { h.Del("X-Capybara-Request") }, 403},
			{c, func(h http.Header) { h.Set("Origin", "https://other.invalid") }, 403},
			{c, func(h http.Header) { h.Set("Sec-Fetch-Site", "cross-site") }, 403},
		} {
			r := speedRequest(tc.cookie, method, "bytes=1", nil)
			if tc.edit != nil {
				tc.edit(r.Header)
			}
			got := runSpeed(h, r)
			if got.Code != tc.want || got.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("%s: %d, want %d", method, got.Code, tc.want)
			}
		}
	}
	for _, method := range []string{"HEAD", "DELETE", "OPTIONS", "PUT"} {
		w := runSpeed(h, speedRequest(c, method, "bytes=1", nil))
		if w.Code != 405 || w.Header().Get("Allow") != "GET, POST" {
			t.Errorf("%s: %d", method, w.Code)
		}
	}
	router.version[0]++
	if w := runSpeed(h, speedRequest(c, "GET", "bytes=0", nil)); w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestSpeedRequests(t *testing.T) {
	h := newHandler(t, &fakeRouter{})
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, query := range []string{"", "size=1", "bytes=", "bytes=+1", "bytes=-1", "bytes=1.5", "bytes=16777217", "bytes=999999999999999999999999",
		"bytes=1&bytes=1", "bytes=1&extra=2", "bytes=1;bad", "bytes=%20"} {
		if w := runSpeed(h, speedRequest(c, "GET", query, nil)); w.Code != 400 {
			t.Errorf("%q: %d", query, w.Code)
		}
	}
	if w := runSpeed(h, speedRequest(c, "GET", "bytes=0", strings.NewReader("x"))); w.Code != 400 {
		t.Errorf("GET body: %d", w.Code)
	}
	w := runSpeed(h, speedRequest(c, "GET", "bytes=0", nil))
	if w.Code != 204 || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store, no-transform" {
		t.Fatal("latency probe")
	}
	w = runSpeed(h, speedRequest(c, "GET", "bytes=65543", nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Length") != "65543" ||
		w.Header().Get("Content-Encoding") != "" || w.Header().Get("Cache-Control") != "no-store, no-transform" || w.Body.Len() != 65543 {
		t.Fatalf("download: %d, %v, length %d", w.Code, w.Header(), w.Body.Len())
	}
	block := w.Body.Bytes()
	if !bytes.Equal(block[:7], block[65536:]) || bytes.Count(block, []byte{0}) > len(block)/2 {
		t.Fatal("unexpected download payload")
	}
}

type speedReader func([]byte) (int, error)

func (read speedReader) Read(p []byte) (int, error) { return read(p) }

func TestSpeedUpload(t *testing.T) {
	h := newHandler(t, &fakeRouter{})
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		n       int
		body    string
		chunked bool
		want    int
	}{
		{0, "", false, 400}, {1, "x", false, 204}, {3, "xy", false, 400}, {2, "xyz", false, 413},
		{2, "xy", true, 204}, {3, "xy", true, 400}, {2, "xyz", true, 413},
	} {
		r := speedRequest(c, "POST", "bytes="+strconv.Itoa(tc.n), strings.NewReader(tc.body))
		if tc.chunked {
			r.ContentLength = -1
			r.TransferEncoding = []string{"chunked"}
		}
		w := runSpeed(h, r)
		if w.Code != tc.want || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store, no-transform" {
			t.Errorf("%+v: %d", tc, w.Code)
		}
	}
	for _, key := range []string{"Content-Type", "Content-Encoding"} {
		r := speedRequest(c, "POST", "bytes=1", strings.NewReader("x"))
		r.Header.Set(key, "gzip")
		if w := runSpeed(h, r); w.Code != 415 {
			t.Errorf("%s: %d", key, w.Code)
		}
	}
	bad := speedReader(func([]byte) (int, error) { return 0, io.ErrUnexpectedEOF })
	if w := runSpeed(h, speedRequest(c, "POST", "bytes=5", bad)); w.Code != 400 {
		t.Fatalf("interrupted: %d", w.Code)
	}
	// 即使请求体没有长度且持续发送, 检查超长也仅需额外读取一个字节.
	total := 0
	stream := speedReader(func(p []byte) (int, error) { total += len(p); return len(p), nil })
	if w := runSpeed(h, speedRequest(c, "POST", "bytes=3", stream)); w.Code != 413 || total != 4 {
		t.Fatalf("oversize: %d, read %d", w.Code, total)
	}
	if w := runSpeed(h, speedRequest(c, "POST", "bytes=16777216", io.LimitReader(stream, 16<<20))); w.Code != 204 {
		t.Fatalf("max upload: %d", w.Code)
	}
	// 反复中止大文件上传, 每次只需读第一块, 后续请求仍能正常分配名额.
	for range 5 {
		ctx, cancel := context.WithCancel(t.Context())
		reads := 0
		canceling := speedReader(func(p []byte) (int, error) {
			reads++
			cancel()
			return len(p), nil
		})
		r := speedRequest(c, "POST", "bytes=16777216", canceling)
		w := runSpeed(h, r.WithContext(ctx))
		cancel()
		if reads != 1 || w.Code != 400 {
			t.Fatalf("cancel: HTTP %d, %d reads", w.Code, reads)
		}
	}
}

type speedSink struct {
	*httptest.ResponseRecorder
	cancel      context.CancelFunc
	calls, size int
}

func (s *speedSink) Write(p []byte) (int, error) {
	s.calls++
	s.size += len(p)
	if s.cancel != nil {
		s.cancel()
	}
	return len(p), nil
}

func TestSpeedStreaming(t *testing.T) {
	h := newHandler(t, &fakeRouter{})
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r := speedRequest(c, "GET", "bytes=16777216", nil)
	sink := &speedSink{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(sink, r)
	if sink.size != 16<<20 || sink.calls != 256 {
		t.Fatalf("download: %d bytes in %d blocks", sink.size, sink.calls)
	}
	for range 5 {
		ctx, cancel := context.WithCancel(t.Context())
		sink = &speedSink{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
		h.ServeHTTP(sink, r.WithContext(ctx))
		cancel()
		if sink.calls != 1 || sink.size != 64<<10 {
			t.Fatalf("cancel: %d blocks, %d bytes", sink.calls, sink.size)
		}
	}
}

func TestSpeedConcurrency(t *testing.T) {
	h := newHandler(t, &fakeRouter{})
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	entered, release := make(chan struct{}, 4), make(chan struct{})
	result := make(chan int, 4)
	defer func() {
		close(release)
		for range 4 {
			if status := <-result; status != 204 {
				t.Errorf("upload: %d", status)
			}
		}
	}()
	for range 4 {
		go func() {
			reader := speedReader(func(p []byte) (int, error) {
				entered <- struct{}{}
				<-release
				p[0] = 'x'
				return 1, io.EOF
			})
			result <- runSpeed(h, speedRequest(c, "POST", "bytes=1", reader)).Code
		}()
	}
	for range 4 {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("uploads did not start")
		}
	}
	for _, method := range []string{"GET", "POST"} {
		w := runSpeed(h, speedRequest(c, method, "bytes=1", nil))
		if w.Code != 429 || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d", method, w.Code)
		}
	}
	if w := runSpeed(h, speedRequest(c, "GET", "bytes=0", nil)); w.Code != 204 {
		t.Errorf("probe during transfer: %d", w.Code)
	}
}
