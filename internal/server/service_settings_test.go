package server

import (
	"context"
	"encoding/json"
	"syscall"
	"testing"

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
	h.activity.RLock()
	w := settingRequest(h, c, settingsPath, "PUT", body, nil)
	h.activity.RUnlock()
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
