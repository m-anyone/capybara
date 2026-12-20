package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"
)

// 导入和导出期间保持配置一致. 普通设置写入与手动重启在迁移结束后可重试.
func (a *api) setting(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete:
			finish := a.beginActivity(w, sharedChange)
			if finish == nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			defer finish()
		}
		next(w, r)
	}
}

// 配置导出、预览和导入共用独占锁, 保护读取快照和写入时的一致性.
func (a *api) configTransfer(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodPost, http.MethodPut:
	default:
		w.Header().Set("Allow", "GET, POST, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && !allowWrite(w, r) {
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	finish := a.beginActivity(w, exclusiveChange)
	if finish == nil {
		// 后台回滚或分步恢复也会占用迁移锁. 查询进度, 让当前请求同样得到恢复提示.
		if _, pending, err := a.db.ConfigImportStatus(r.Context()); err == nil && pending && w.Header().Get("X-Capybara-Reboot-Pending") == "" {
			retryImportRecovery(w)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer finish()
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(30 * time.Second))
	_ = controller.SetWriteDeadline(time.Now().Add(65 * time.Second))
	var data []byte
	if r.Method != http.MethodGet {
		var ok bool
		data, ok = readConfigBackup(w, r)
		if !ok {
			return
		}
		setConfigSize(w, len(data))
	}
	a.configBackup(w, r, data)
}

func readConfigBackup(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBackupBytes))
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

func preview(w http.ResponseWriter, summary any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(summary)
}
