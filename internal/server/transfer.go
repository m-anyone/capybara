package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"capybara/internal/backup"
)

// 导入和导出期间保持配置一致. 普通设置写入与手动重启在迁移结束后可重试.
func (a *api) setting(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete:
			finish := a.beginActivity(sharedChange)
			if finish == nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			defer finish()
		}
		next(w, r)
	}
}

func (a *api) transfer(native bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodPost, http.MethodPut:
		default:
			w.Header().Set("Allow", "GET, POST, PUT")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !sameOrigin(r) || (native && r.Method == http.MethodPut && r.Header.Get("X-Capybara-Confirm") != "restore-openwrt") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if (native || r.Method != http.MethodGet) && !allowWrite(w, r) {
			return
		}
		if !a.authorized(w, r, sessionID(r)) {
			return
		}
		// 一次只处理一份归档, 限制路由器内存占用及 sysupgrade 临时清单的并发访问.
		finish := a.beginActivity(exclusiveChange)
		if finish == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer finish()
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Now().Add(30 * time.Second))
		_ = controller.SetWriteDeadline(time.Now().Add(65 * time.Second))
		var data []byte
		if r.Method != http.MethodGet {
			kind, limit := "application/json", maxBackupBytes
			if native {
				kind, limit = "application/gzip", backup.MaxBytes
			}
			var ok bool
			data, ok = readBackup(w, r, kind, int64(limit))
			if !ok {
				return
			}
			setArchiveSize(w, len(data))
		}
		if native {
			a.openwrtBackup(w, r, data)
		} else {
			a.configBackup(w, r, data)
		}
	}
}

func readBackup(w http.ResponseWriter, r *http.Request, kind string, limit int64) ([]byte, bool) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != kind {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil, false
	}
	if err != nil || len(data) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	return data, true
}

func download(w http.ResponseWriter, name, kind string, data []byte) {
	setArchiveSize(w, len(data))
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write(data)
}

func preview(w http.ResponseWriter, summary any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(summary)
}
