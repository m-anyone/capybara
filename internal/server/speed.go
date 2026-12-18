package server

import (
	"crypto/rand"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxSpeedBytes  = 16 << 20
	speedBlockSize = 64 << 10
	speedMediaType = "application/octet-stream"
)

// 每个服务实例预生成一块随机数据, 下载时所有请求只读复用.
// 上传和下载共享四个传输名额, 延迟探测可独立进行.
func (a *api) speed() http.HandlerFunc {
	block := make([]byte, speedBlockSize)
	rand.Read(block)
	active := make(chan struct{}, 4)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, no-transform")
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !sameOrigin(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !allowWrite(w, r) || !a.authorized(w, r, sessionID(r)) {
			return
		}
		n, ok := speedSize(w, r)
		if !ok {
			return
		}
		if n == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		controller := http.NewResponseController(w)
		deadline := time.Now().Add(30 * time.Second)
		_ = controller.SetWriteDeadline(deadline)
		if r.Method == http.MethodPost {
			_ = controller.SetReadDeadline(deadline)
			speedUpload(w, r, n)
			return
		}
		w.Header().Set("Content-Type", speedMediaType)
		w.Header().Set("Content-Length", strconv.Itoa(n))
		for n > 0 && r.Context().Err() == nil {
			size := min(n, len(block))
			written, err := w.Write(block[:size])
			if err != nil || written != size {
				return
			}
			n -= written
		}
	}
}

// 仅接受单一 bytes 参数, 使用规范十进制表示, 拒绝带请求体的 GET.
func speedSize(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw, ok := strings.CutPrefix(r.URL.RawQuery, "bytes=")
	n, err := strconv.Atoi(raw)
	if !ok || err != nil || n < 0 || n > maxSpeedBytes || raw != strconv.Itoa(n) ||
		(r.Method == http.MethodPost && n == 0) ||
		(r.Method == http.MethodGet && (r.ContentLength != 0 || len(r.TransferEncoding) > 0)) {
		w.WriteHeader(http.StatusBadRequest)
		return 0, false
	}
	return n, true
}

func speedUpload(w http.ResponseWriter, r *http.Request, n int) {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != speedMediaType || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) != 0 {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if r.ContentLength > int64(n) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	if r.ContentLength >= 0 && r.ContentLength != int64(n) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// 对分块上传也限制实际读取量, 读到完整请求体并核对长度后才确认.
	r.Body = http.MaxBytesReader(w, r.Body, int64(n))
	count, err := io.Copy(io.Discard, speedBody{r})
	var limit *http.MaxBytesError
	switch {
	case errors.As(err, &limit):
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	case err != nil || count != int64(n) || r.Context().Err() != nil:
		w.WriteHeader(http.StatusBadRequest)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// 在每个数据块之间检查客户端是否已取消测速, 及时释放并发名额.
type speedBody struct{ request *http.Request }

func (b speedBody) Read(p []byte) (int, error) {
	if err := b.request.Context().Err(); err != nil {
		return 0, err
	}
	return b.request.Body.Read(p)
}
