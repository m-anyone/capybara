package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

func readResetRevision(t *testing.T, h http.Handler, c *http.Cookie, mac string) string {
	t.Helper()
	w := settingRequest(h, c, resetPath+"?mac="+mac, "GET", "", nil)
	var reply struct{ Revision string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || !openwrt.ValidRevision(reply.Revision) {
		t.Fatalf("read reset revision: HTTP %d", w.Code)
	}
	return reply.Revision
}

func TestTrafficResetStaleConfirmation(t *testing.T) {
	r := &resetRouter{fakeRouter: &fakeRouter{}, live: openwrt.Traffic{Upload: 12}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db"))).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if w := settingRequest(h, nil, resetPath+"?mac="+trafficMAC, "GET", "", nil); w.Code != 401 {
		t.Fatalf("anonymous request: HTTP %d", w.Code)
	}
	for _, query := range []string{"", "?mac=all", "?mac=" + peerMAC + "&mac=" + trafficMAC} {
		if w := settingRequest(h, c, resetPath+query, "GET", "", nil); w.Code != 400 {
			t.Fatalf("invalid reset query %s: HTTP %d", query, w.Code)
		}
	}
	peer := readResetRevision(t, h, c, peerMAC)
	before := readResetRevision(t, h, c, trafficMAC)
	if w := resetRequest(h, c, resetPayload(before), nil); w.Code != 204 {
		t.Fatal(w.Code)
	}
	r.live.Upload = 57
	var output bytes.Buffer
	h.logs = diagnostics.New(&output, &output)
	// 同一秒内旧页面再次确认也必须保留上次重置后新增的计数.
	w := resetRequest(h, c, resetPayload(before), nil)
	if w.Code != 412 || w.Header().Get("X-Capybara-Reset-Changed") != "1" || r.commits != 1 {
		t.Fatalf("stale reset: HTTP %d, commits=%d", w.Code, r.commits)
	}
	if !strings.Contains(output.String(), `"reason":"conflict"`) {
		t.Fatal("stale reset should be reported as a conflict")
	}
	if saved, err := h.db.TrafficReset(t.Context(), trafficMAC); err != nil || saved.Upload != 12 {
		t.Fatalf("lost baseline: %+v, %v", saved, err)
	}
	if readResetRevision(t, h, c, peerMAC) != peer {
		t.Fatal("other device changed")
	}
	after := readResetRevision(t, h, c, trafficMAC)
	if w := resetRequest(h, c, resetPayload(after), nil); w.Code != 204 || r.commits != 2 {
		t.Fatalf("confirmed reset: HTTP %d, commits=%d", w.Code, r.commits)
	}
}
