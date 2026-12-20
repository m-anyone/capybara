package server

import (
	"context"
	"encoding/json"
	"strings"
	"syscall"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const settingsPath = sessionPath + "/settings"

func TestServiceSettings(t *testing.T) {
	const body = `{"port":9090,"expectedPort":8888}`
	checkSettingAuthorization(t, settingsPath, body)
	h := newHandler(t, &fakeRouter{}).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	read := func(want serviceSettings) {
		t.Helper()
		w := settingRequest(h, c, settingsPath, "GET", "", nil)
		var got serviceSettings
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got != want {
			t.Fatalf("read: %d %s, want %+v", w.Code, w.Body, want)
		}
	}
	port := 8888
	h.runtime.Port = func() int { return port }
	read(serviceSettings{8888, true})
	if w := settingRequest(h, c, settingsPath, "PUT", body, nil); w.Code != 422 {
		t.Fatal("expected fixed port")
	}
	var calls int
	h.runtime.ChangePort = func(ctx context.Context, value int, save func(context.Context) error) error {
		calls++
		if value == 9000 {
			return syscall.EADDRINUSE
		}
		if err := save(ctx); err != nil {
			return err
		}
		port = value
		return nil
	}
	for _, data := range []string{`{}`, `{"port":9090}`, `{"port":9090,"expectedPort":null}`, `{"port":9090,"expectedPort":0}`, `{"port":9090,"expectedPort":65536}`, `{"port":22,"expectedPort":8888}`, `{"port":0}`, `{"port":22}`, `{"port":65536}`, `{"port":"9999"}`, `{"port":8.5}`,
		`{"port":2048,"port":9999}`, `{"port":9999,"address":"localhost"}`} {
		if w := settingRequest(h, c, settingsPath, "PUT", data, nil); w.Code != 400 {
			t.Fatalf("accepted %s: %d", data, w.Code)
		}
	}
	h.migration.RLock()
	w := settingRequest(h, c, settingsPath, "PUT", body, nil)
	h.migration.RUnlock()
	if w.Code != 503 || calls != 0 {
		t.Fatal("concurrent change")
	}
	if w := settingRequest(h, c, settingsPath, "PUT", `{"port":9000,"expectedPort":8888}`, nil); w.Code != 409 {
		t.Fatal("expected port conflict")
	}
	read(serviceSettings{8888, false})
	if saved, _ := h.db.Port(t.Context()); saved != store.DefaultPort {
		t.Fatal("persisted occupied port")
	}
	w = settingRequest(h, c, settingsPath, "PUT", body, nil)
	if w.Code != 200 || w.Header().Get("X-Capybara-Port") != "9090" || w.Header().Get("Connection") != "close" {
		t.Fatalf("port not applied: %d %v", w.Code, w.Header())
	}
	read(serviceSettings{9090, false})
	if saved, _ := h.db.Port(t.Context()); saved != 9090 {
		t.Fatal("port not persisted")
	}
	if w = settingRequest(h, c, settingsPath, "PUT", body, nil); w.Code != 200 || calls != 2 {
		t.Fatal("reapplied same port")
	}
	stale := `{"port":9999,"expectedPort":8888}`
	if w = settingRequest(h, c, settingsPath, "PUT", stale, nil); w.Code != 412 || calls != 2 || w.Header().Get("X-Capybara-Port") != "" {
		t.Fatalf("stale port: HTTP %d, changes=%d", w.Code, calls)
	}
	if saved, _ := h.db.Port(t.Context()); saved != 9090 || port != 9090 {
		t.Fatalf("port changed: %d/%d", port, saved)
	}
	if w = settingRequest(h, c, settingsPath, "PUT", `{"port":9999,"expectedPort":9090}`, nil); w.Code != 200 || port != 9999 || calls != 3 {
		t.Fatalf("confirmed port: HTTP %d, changes=%d", w.Code, calls)
	}
}

func TestRestoreServicePort(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	data := strings.Replace(backupV1, `"port":8080`, `"port":9090`, 1)
	restore := func(want int, changed string) {
		t.Helper()
		w := confirmedImport(t, h, c, data)
		if w.Code != want || w.Header().Get("X-Capybara-Port") != changed {
			t.Fatalf("restore: %d %v", w.Code, w.Header())
		}
	}
	restore(423, "")
	// -listen 与备份中的端口碰巧相同时, 仍应保护数据库中单独保存的端口.
	h.runtime.Port = func() int { return 9090 }
	restore(423, "")
	port := store.DefaultPort
	h.runtime.Port = func() int { return port }
	occupied := true
	h.runtime.ChangePort = func(ctx context.Context, next int, save func(context.Context) error) error {
		if row, err := h.db.PendingConfigImport(ctx); err != nil || row == nil || row.Pending != 0 {
			t.Fatalf("missing recovery record before port switch: %v", err)
		}
		if occupied {
			return syscall.EADDRINUSE
		}
		if err := save(ctx); err != nil {
			return err
		}
		port = next
		return nil
	}
	restore(423, "")
	if row, err := h.db.PendingConfigImport(t.Context()); err != nil || row != nil {
		t.Fatalf("pending record after port conflict: %v", err)
	}
	if r.writes != 0 {
		t.Fatal("started migration before checking new port")
	}
	occupied = false
	r.writeErr = openwrt.ErrHostConflict
	restore(409, "")
	if saved, _ := h.db.Port(t.Context()); port != store.DefaultPort || saved != port {
		t.Fatal("failed migration changed port")
	}
	r.writeErr = nil
	restore(204, "9090")
	// 固定监听端口时, 备份与持久化端口相同即可继续恢复其他设置.
	h.runtime.Port = func() int { return 8888 }
	h.runtime.ChangePort = nil
	data = strings.Replace(data, "Office-Router", "fixed-port", 1)
	restore(204, "")
	if saved, _ := h.db.Port(t.Context()); port != 9090 || saved != port || r.hostname != "fixed-port" {
		t.Fatal("restoring a matching port must keep the listener override and update the hostname")
	}
}
