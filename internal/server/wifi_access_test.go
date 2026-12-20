package server

import (
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestWiFiSnapshotValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, raw := range []string{
		"null", "{}", "[]",
		`{"gateway":"192.168.245.1","internet":true,"lan":false}`,
		`{"gateway":"bad","internet":true,"lan":false,"admin":false}`,
		`{"gateway":null,"internet":true,"lan":false,"admin":false}`,
		`{"gateway":"","internet":true,"lan":false,"admin":null}`,
		`{"gateway":"","internet":true,"lan":false,"admin":false,"admin":true}`,
		`{"gateway":"","internet":true,"lan":false,"admin":false,"ignored":true}`,
	} {
		body := strings.TrimSuffix(wifiToggle, "}") + `,"expectedAccess":` + raw + "}"
		if w := wifiRequest(h, c, "PUT", body, nil); w.Code != 400 || r.writes != 0 {
			t.Fatalf("invalid snapshot accepted: %s, HTTP %d", raw, w.Code)
		}
	}
}

func TestWiFiSnapshotConflict(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if w := wifiRequest(h, c, "POST", wifiAdd, nil); w.Code != 200 {
		t.Fatal(w.Code)
	}
	update := func(fields string, status int) {
		t.Helper()
		body := strings.TrimSuffix(wifiToggle, "}") + "," + fields + "}"
		if w := wifiRequest(h, c, "PUT", body, nil); w.Code != status {
			t.Fatalf("expected %d, got %d", status, w.Code)
		}
	}
	update(`"admin":true,"expectedAccess":{"gateway":"","internet":false,"lan":false,"admin":false}`, 200)
	const snapshot = `"expectedAccess":{"gateway":"192.168.45.1","internet":true,"lan":false,"admin":true}`
	update(`"admin":false,`+snapshot, 200)
	update(`"lan":true,"admin":true,`+snapshot, 409)
	if n := r.config.Networks[0]; n.Admin || n.LAN {
		t.Fatalf("permissions overwritten: %+v", n)
	}
}
