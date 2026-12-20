package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	id := previewRevision(t, h, c, backupV1)
	if err := h.db.SetPort(t.Context(), 8888); err != nil {
		t.Fatal(err)
	}
	if w := configRequest(h, c, "PUT", backupV1, withPreview(id)); w.Code != 412 {
		t.Fatalf("stale port: HTTP %d", w.Code)
	}
	if port, err := h.db.Port(t.Context()); err != nil || port != 8888 {
		t.Fatalf("port after conflict: %d, %v", port, err)
	}
}

func TestConfigPreviewAfterRecovery(t *testing.T) {
	r := &fakeRouter{hostname: "before", zone: "UTC"}
	h := newHandler(t, r).(*api)
	defer h.WaitForSetup()
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	id := previewRevision(t, h, c, backupV1)
	h.router = &failingZoneRouter{r, true}
	if w := configRequest(h, c, "PUT", backupV1, withPreview(id)); w.Code != 503 || r.hostname != "Office-Router" {
		t.Fatalf("expected pending hostname: HTTP %d, %s", w.Code, r.hostname)
	}
	checkPendingSteps(t, h, 1<<importHostnameStep)
	// 另一端保留了导入前的预览. 故障解除后先回滚设备名, 再核对期间发生的外部编辑.
	h.router = r
	r.hosts = []openwrt.Host{{Name: "external.lan", IP: "192.168.1.8"}}
	w := configRequest(h, c, "PUT", backupV1, withPreview(id))
	if w.Code != 412 || r.zone != "UTC" || r.hostname != "before" || len(r.hosts) != 1 || r.hosts[0].Name != "external.lan" {
		t.Fatalf("expected reconfirmation after recovery: HTTP %d, %s, %s", w.Code, r.zone, r.hostname)
	}
	checkPendingSteps(t, h, 0)
	if w := confirmedImport(t, h, c, backupV1); w.Code != 204 || r.hostname != "Office-Router" {
		t.Fatalf("new preview after recovery: HTTP %d, %s", w.Code, r.hostname)
	}
}
