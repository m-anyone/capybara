package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const forgetPath = sessionPath + "/device-forget"

// 设备列表包含 UCI 中的当前限速值. 故障注入用于模拟不同清理阶段停服.
type cleanupRouter struct {
	*limitRouter
	invalid    bool
	failIP     bool
	recoveries int
}

func (r *cleanupRouter) DeviceInventory(ctx context.Context) (openwrt.DeviceInventory, error) {
	snapshot, err := r.fakeRouter.DeviceInventory(ctx)
	snapshot.ConfigError = r.invalid
	for _, limit := range r.config.Limits {
		found := false
		for i := range snapshot.Configured {
			d := &snapshot.Configured[i]
			if d.MAC == limit.MAC {
				d.LimitUpload, d.LimitDownload = limit.Upload, limit.Download
				found = true
			}
		}
		if !found {
			snapshot.Configured = append(snapshot.Configured, openwrt.Device{MAC: limit.MAC, LimitUpload: limit.Upload, LimitDownload: limit.Download})
		}
	}
	return snapshot, err
}

func (r *cleanupRouter) SetDeviceIP(ctx context.Context, mac, version, value string) (openwrt.DeviceIPState, error) {
	if r.failIP {
		return openwrt.DeviceIPState{}, context.DeadlineExceeded
	}
	return r.fakeRouter.SetDeviceIP(ctx, mac, version, value)
}

func (r *cleanupRouter) RecoverDeviceHostname(context.Context) error {
	r.recoveries++
	return nil
}

func newCleanupAPI(t *testing.T) (*api, *cleanupRouter, *http.Cookie) {
	t.Helper()
	r := &fakeRouter{zone: "Asia/Shanghai", deviceNames: map[string]string{deviceNameMAC: "phone"}, deviceIPs: map[string]string{deviceNameMAC: "192.168.1.4"}}
	a := newHandler(t, r).(*api)
	t.Cleanup(a.WaitForSetup)
	client := &cleanupRouter{limitRouter: &limitRouter{fakeRouter: r, config: openwrt.LimitConfig{
		Limits: []openwrt.DeviceLimit{{MAC: deviceNameMAC, Upload: 1024, Download: 2048}},
	}}}
	a.router = client
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	return a, client, c
}

func forget(t *testing.T, a *api, c *http.Cookie, d openwrt.Device, want int) {
	t.Helper()
	body := fmt.Sprintf(`{"mac":%q,"revision":%q}`, strings.ToUpper(d.MAC), d.ForgetRevision)
	w := settingRequest(a, c, forgetPath, "POST", body, archiveHeaders)
	if w.Code != want {
		t.Fatalf("forget %s: HTTP %d, want %d", d.MAC, w.Code, want)
	}
}

func TestForgetDeviceAuthorization(t *testing.T) {
	a, r, c := newCleanupAPI(t)
	r.reads = 0
	body := `{"mac":"` + deviceNameMAC + `","revision":"` + strings.Repeat("a", 32) + `"}`
	for _, tc := range []struct {
		method, body string
		cookie       *http.Cookie
		headers      func(http.Header)
		want         int
	}{
		{"GET", "", c, nil, 405}, {"POST", body, nil, archiveHeaders, 401}, {"POST", body, c, nil, 403},
		{"POST", body, c, func(h http.Header) { archiveHeaders(h); h.Set("Origin", "http://other.invalid") }, 403},
		{"POST", strings.Replace(body, deviceNameMAC, "ff:ff:ff:ff:ff:ff", 1), c, archiveHeaders, 400},
		{"POST", strings.Replace(body, "revision", "lastSeen", 1), c, archiveHeaders, 400},
		{"POST", strings.Replace(body, "}", `,"force":true}`, 1), c, archiveHeaders, 400},
	} {
		if w := settingRequest(a, tc.cookie, forgetPath, tc.method, tc.body, tc.headers); w.Code != tc.want {
			t.Fatalf("%s: %d, want %d", tc.body, w.Code, tc.want)
		}
	}
	if r.reads != 0 || r.writes != 0 {
		t.Fatal("invalid requests reached router")
	}
}

func TestForgetDeviceVersionAndBlock(t *testing.T) {
	a, r, c := newCleanupAPI(t)
	ctx := t.Context()
	seen := time.Now().Add(-time.Hour).Unix()
	if err := a.db.RecordDeviceHistory(ctx, []store.DeviceHistory{{MAC: deviceNameMAC, LastSeen: seen}}); err != nil {
		t.Fatal(err)
	}
	first := listDevices(t, a, c)[0]
	r.deviceNames[deviceNameMAC] = "renamed"
	forget(t, a, c, first, 412)
	second := listDevices(t, a, c)[0]
	r.config.Limits[0].Upload++
	forget(t, a, c, second, 412)
	d := listDevices(t, a, c)[0]
	r.blocked = []openwrt.DeviceBlock{{MAC: deviceNameMAC, Note: "guest"}}
	forget(t, a, c, d, 412)
	if blocked := listDevices(t, a, c)[0]; blocked.ForgetRevision != "" || !blocked.Blocked {
		t.Fatal(blocked)
	}
	r.blocked = nil
	r.invalid = true
	forget(t, a, c, d, 422)
	r.invalid = false
	r.devices = []openwrt.Device{{MAC: deviceNameMAC, Connection: "wifi"}}
	forget(t, a, c, d, 412)
	r.devices = nil
	forget(t, a, c, d, 412)
	if r.writes != 0 || historyRows(t, a)[deviceNameMAC].LastSeen <= seen {
		t.Fatal("stale confirmation changed settings")
	}
	confirmed := listDevices(t, a, c)[0]
	r.deviceNames[otherMAC] = "printer"
	forget(t, a, c, confirmed, 204)
	if rows := listDevices(t, a, c); len(rows) != 1 || rows[0].MAC != otherMAC || rows[0].LastSeen != 0 || rows[0].Hostname != "printer" {
		t.Fatal(rows)
	} else {
		forget(t, a, c, rows[0], 204)
	}
	forget(t, a, c, confirmed, 412)
	if len(listDevices(t, a, c)) != 0 || len(historyRows(t, a)) != 0 || r.writes != 4 {
		t.Fatal("incomplete cleanup", r.writes)
	}
}
