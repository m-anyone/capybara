package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

func previewRevision(t *testing.T, h http.Handler, c *http.Cookie, body string) string {
	t.Helper()
	w := configRequest(h, c, "POST", body, nil)
	var got configPreview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !openwrt.ValidRevision(got.Revision) {
		t.Fatalf("preview: HTTP %d", w.Code)
	}
	return got.Revision
}

func withPreview(revision string) func(http.Header) {
	return func(h http.Header) { h.Set(previewHeader, revision) }
}

func confirmedImport(t *testing.T, h http.Handler, c *http.Cookie, body string) *httptest.ResponseRecorder {
	t.Helper()
	return configRequest(h, c, "PUT", body, withPreview(previewRevision(t, h, c, body)))
}

func TestConfigPreviewConflict(t *testing.T) {
	r := &fakeRouter{zone: "UTC", hostname: "office"}
	h := newHandler(t, r).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	id := previewRevision(t, h, c, backupV1)
	for _, edit := range []func(http.Header){nil, withPreview("bad"), func(h http.Header) {
		h.Add(previewHeader, id)
		h.Add(previewHeader, id)
	}} {
		if w := configRequest(h, c, "PUT", backupV1, edit); w.Code != 400 {
			t.Fatalf("invalid preview header: HTTP %d", w.Code)
		}
	}
	// 文件内容以及目标设备上要替换的配置都属于用户确认的范围.
	reject := func(body string) {
		t.Helper()
		w := configRequest(h, c, "PUT", body, withPreview(id))
		if w.Code != 412 || r.writes != 0 || w.Body.Len() != 0 {
			t.Fatalf("stale preview: HTTP %d, writes=%d", w.Code, r.writes)
		}
		if row, err := h.db.PendingConfigImport(t.Context()); row != nil || err != nil {
			t.Fatalf("unexpected import journal: %v, %v", row != nil, err)
		}
	}
	reject(backupV1 + " ")
	r.zone = "Asia/Shanghai"
	reject(backupV1)
	r.zone = "UTC"
	r.hostname = "changed"
	reject(backupV1)
	r.hostname = "office"
	if err := h.db.SetDeviceNote(t.Context(), "02:00:00:00:00:02", "", "新备注"); err != nil {
		t.Fatal(err)
	}
	reject(backupV1)
	if w := confirmedImport(t, h, c, backupV1); w.Code != 204 {
		t.Fatalf("reconfirmed import: HTTP %d", w.Code)
	}
}

func TestConfigPreviewPortScope(t *testing.T) {
	h := newHandler(t, &fakeRouter{zone: "UTC"}).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	legacy := previewRevision(t, h, c, backupV1)
	withPort := strings.Replace(backupV1, `"maxSessions"`, `"port":9090,"maxSessions"`, 1)
	id := previewRevision(t, h, c, withPort)
	if err := h.db.SetPort(t.Context(), 8888); err != nil {
		t.Fatal(err)
	}
	if w := configRequest(h, c, "PUT", withPort, withPreview(id)); w.Code != 412 {
		t.Fatalf("stale port: HTTP %d", w.Code)
	}
	if w := configRequest(h, c, "PUT", backupV1, withPreview(legacy)); w.Code != 204 {
		t.Fatalf("legacy backup: HTTP %d", w.Code)
	}
	if port, err := h.db.Port(t.Context()); err != nil || port != 8888 {
		t.Fatalf("legacy port: %d, %v", port, err)
	}
}

func TestConfigPreviewAfterRecovery(t *testing.T) {
	h, r, before := interruptedImport(t, 4)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	id := previewRevision(t, h, c, backupV1)
	w := configRequest(h, c, "PUT", backupV1, withPreview(id))
	if w.Code != 412 || r.zone != before.Timezone || r.hostname != before.Hostname {
		t.Fatalf("expected reconfirmation after recovery: HTTP %d, %s, %s", w.Code, r.zone, r.hostname)
	}
}
