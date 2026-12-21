package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

func writeJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

// 写操作还要求客户端显式设置自定义请求头.
func allowWrite(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Capybara-Request") != "1" {
		w.WriteHeader(http.StatusForbidden)
		return false
	}
	return true
}

// 设置页共用读写方法与会话校验.
func (a *api) authorizeSetting(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		if !allowWrite(w, r) {
			return false
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return false
	}
	return a.authorized(w, r, sessionID(r))
}

// 任务查询和 POST 操作共用同源校验. 路由可进一步限制允许的方法.
func (a *api) authorizeUpdate(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !allowWrite(w, r) {
			return false
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return false
	}
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return false
	}
	if !a.authorized(w, r, sessionID(r)) {
		return false
	}
	if r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	if r.Method == http.MethodGet {
		if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 0)); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return false
		}
	}
	return true
}

func readField(w http.ResponseWriter, r *http.Request, field string, limit int64) (string, bool) {
	var value string
	if !readObject(w, r, limit, map[string]any{field: &value}) {
		return "", false
	}
	if value == "" {
		w.WriteHeader(http.StatusBadRequest)
		return "", false
	}
	return value, true
}

func readObject(w http.ResponseWriter, r *http.Request, limit int64, fields map[string]any) bool {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if decodeFields(dec, fields) {
		if _, err := dec.Token(); err == io.EOF {
			return true
		}
	}
	w.WriteHeader(http.StatusBadRequest)
	return false
}

// 可选字段可以省略. 显式传入时必须提供目标类型的值.
type optionalField struct{ target any }

func (f *optionalField) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return errors.New("null optional field")
	}
	return json.Unmarshal(data, f.target)
}

// 每个请求传入独立的字段表. 逐项匹配并移除, 同时检查大小写与重复键.
func decodeFields(dec *json.Decoder, fields map[string]any) bool {
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil || dec.Decode(fields[name]) != nil {
			return false
		}
		delete(fields, name)
	}
	end, err := dec.Token()
	for _, remaining := range fields {
		if _, optional := remaining.(*optionalField); !optional {
			return false
		}
	}
	return err == nil && end == json.Delim('}')
}

func sameOrigin(r *http.Request) bool {
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	origin, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
	// no-referrer 可能把同源 POST 的 Origin 设为 null, 此时使用浏览器的同源标志.
	sameOrigin := origin == scheme+r.Host || (origin == "" && r.Method == http.MethodGet) ||
		((origin == "null" || origin == "") && site == "same-origin")
	return sameOrigin && (site == "" || site == "same-origin" || site == "none")
}
