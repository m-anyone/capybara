package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const deviceAliasPath = sessionPath + "/device-alias"

func changeAlias(t *testing.T, a *api, c *http.Cookie, mac, before, alias string, status int, want string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"mac": strings.ToUpper(mac), "expectedAlias": before, "alias": alias})
	if err != nil {
		t.Fatal(err)
	}
	w := settingRequest(a, c, deviceAliasPath, "PUT", string(body), nil)
	if w.Code != status {
		t.Fatalf("save alias: %d %s, want %d", w.Code, w.Body, status)
	}
	if status == 200 || status == 412 {
		var got map[string]string
		if w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &got) != nil ||
			len(got) != 2 || got["mac"] != mac || got["alias"] != want {
			t.Fatalf("invalid alias response: %s, want %s %q", w.Body, mac, want)
		}
	}
}

func TestDeviceAliasAuthorization(t *testing.T) {
	r := &fakeRouter{}
	a := newHandler(t, r).(*api)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	const body = `{"mac":"` + deviceNameMAC + `","alias":"书房","expectedAlias":""}`
	r.reads = 0
	for _, tc := range []struct {
		method  string
		cookie  *http.Cookie
		headers func(http.Header)
		want    int
	}{
		{"GET", c, nil, 405}, {"POST", c, nil, 405}, {"PUT", nil, nil, 401},
		{"PUT", c, func(h http.Header) { h.Del("X-Capybara-Request") }, 403},
		{"PUT", c, func(h http.Header) { h.Set("Origin", "http://other.invalid") }, 403},
		{"PUT", c, func(h http.Header) { h.Del("Origin") }, 403},
		{"PUT", c, func(h http.Header) { h.Set("Content-Type", "text/plain") }, 415},
	} {
		if w := settingRequest(a, tc.cookie, deviceAliasPath, tc.method, body, tc.headers); w.Code != tc.want {
			t.Fatalf("%s: %d, want %d", tc.method, w.Code, tc.want)
		}
	}
	for _, bad := range []string{
		`{}`, strings.Replace(body, deviceNameMAC, "01:11:22:33:44:55", 1),
		strings.Replace(body, `"alias":"书房",`, "", 1),
		strings.Replace(body, `,"expectedAlias":""`, "", 1),
		strings.Replace(body, `""`, "null", 1),
		strings.Replace(body, `""`, `" 旧 "`, 1),
		strings.Replace(body, `"书房"`, "null", 1),
		strings.Replace(body, "书房", `\ud800`, 1),
		strings.Replace(body, "书房", `\n`, 1),
		strings.Replace(body, "书房", strings.Repeat("灯", 65), 1),
		strings.Replace(body, "}", `,"alias":"覆盖"}`, 1),
		strings.Replace(body, "}", `,"note":"旧备注"}`, 1),
		body + strings.Repeat(" ", 2048),
	} {
		if w := settingRequest(a, c, deviceAliasPath, "PUT", bad, nil); w.Code != 400 {
			t.Fatalf("%q: %d", bad, w.Code)
		}
	}
	if w := settingRequest(a, c, deviceAliasPath+"?mac="+deviceNameMAC, "PUT", body, nil); w.Code != 400 || r.reads != 0 || r.writes != 0 {
		t.Fatal(w.Code, r.reads, r.writes)
	}
}

func TestDeviceAliasEditing(t *testing.T) {
	r := &fakeRouter{zone: "Asia/Shanghai", devices: []openwrt.Device{
		{MAC: deviceNameMAC, Hostname: "phone", Connection: "wifi"}, {MAC: otherMAC, Connection: "wired"},
	}}
	a := newHandler(t, r).(*api)
	var log bytes.Buffer
	a.logs = diagnostics.New(&log, &log)
	a.logs.SetDebug(nil, true)
	login := func() *http.Cookie { return request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0] }
	one, two := login(), login()
	first, second := listDevices(t, a, one)[0], listDevices(t, a, two)[0]
	r.reads = 0
	changeAlias(t, a, one, deviceNameMAC, first.Alias, " 客厅 手机　", 200, "客厅 手机")
	changeAlias(t, a, two, deviceNameMAC, second.Alias, "小明的手机", 412, "客厅 手机")
	// 另一个 MAC 的别名和当前主机名的变化均与本次再次确认独立.
	changeAlias(t, a, two, otherMAC, "", "书房", 200, "书房")
	r.deviceNames = map[string]string{deviceNameMAC: "my-phone"}
	changeAlias(t, a, two, deviceNameMAC, "客厅 手机", "小明的手机", 200, "小明的手机")
	if r.reads != 0 || r.writes != 0 {
		t.Fatal("unexpected router access", r.reads, r.writes)
	}
	rows := listDevices(t, a, one)
	if rows[0].Alias != "小明的手机" || rows[0].Hostname != "my-phone" || !rows[0].Online || rows[1].Alias != "书房" {
		t.Fatal(rows)
	}
	r.devices = nil
	old := listDevices(t, a, two)[0]
	if old.Online || old.Alias != "小明的手机" || historyRows(t, a)[old.MAC].Hostname != "phone" {
		t.Fatal(old)
	}
	changeAlias(t, a, one, old.MAC, old.Alias, "  ", 200, "")
	byMAC := map[string]openwrt.Device{}
	for _, d := range listDevices(t, a, two) {
		byMAC[d.MAC] = d
	}
	if got := byMAC[old.MAC]; got.Alias != "" || got.Hostname != "my-phone" || got.ForgetRevision == old.ForgetRevision || r.writes != 0 {
		t.Fatal(got)
	}
	forget(t, a, two, old, 412)
	if data := log.String(); strings.Contains(data, "小明") || strings.Contains(strings.ToLower(data), deviceNameMAC) || !strings.Contains(data, "devices.alias") {
		t.Fatal("device alias audit")
	}
}

func TestDeviceAliasCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, r, c := newCleanupAPI(t)
		changeAlias(t, a, c, deviceNameMAC, "", "手机", 200, "手机")
		d := listDevices(t, a, c)[0]
		if d.LastSeen != 0 || d.Alias != "手机" {
			t.Fatal(d)
		}
		// 配置清理中断时保留别名, 同 MAC 的编辑暂缓, 清理完成后拒绝旧页面的首次设置.
		r.failIP = true
		forget(t, a, c, d, 424)
		changeAlias(t, a, c, d.MAC, d.Alias, "新手机", 424, "")
		if got := listDevices(t, a, c)[0]; got.Alias != d.Alias {
			t.Fatal(got)
		}
		a.history.edits.Lock()
		r.failIP = false
		a.history.edits.Unlock()
		time.Sleep(initialRetry)
		synctest.Wait()
		changeAlias(t, a, c, d.MAC, "", "旧手机", 404, "")
		if rows := listDevices(t, a, c); len(rows) != 0 {
			t.Fatal(rows)
		}
	})
}

func TestForgetAliasOnlyDevice(t *testing.T) {
	a, r, c := newCleanupAPI(t)
	r.deviceNames[otherMAC] = "desktop"
	changeAlias(t, a, c, otherMAC, "", "电脑", 200, "电脑")
	delete(r.deviceNames, otherMAC)
	only := listDevices(t, a, c)[1]
	if only.Connection != "unknown" || only.Alias != "电脑" || only.Hostname != "" {
		t.Fatal(only)
	}
	forget(t, a, c, only, 204)
	if rows := listDevices(t, a, c); len(rows) != 1 || rows[0].MAC != deviceNameMAC {
		t.Fatal(rows)
	}
}

func TestDeviceAliasRetention(t *testing.T) {
	r := &fakeRouter{zone: "Asia/Shanghai", blocked: []openwrt.DeviceBlock{{MAC: otherMAC, Note: "停用"}}}
	a := newHandler(t, r).(*api)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	ctx := t.Context()
	before := time.Now().Add(-deviceRetention - time.Hour).Unix()
	for i, mac := range []string{deviceNameMAC, otherMAC} {
		if err := a.db.RecordDeviceHistory(ctx, []store.DeviceHistory{{MAC: mac, LastSeen: before}}); err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("平板 %d", i)
		changeAlias(t, a, c, mac, "", name, 200, name)
	}
	if !a.expireDevices(ctx) {
		t.Fatal("expiry failed")
	}
	if rows := listDevices(t, a, c); len(rows) != 1 || rows[0].MAC != otherMAC || rows[0].Alias != "平板 1" || !rows[0].Blocked {
		t.Fatal(rows)
	}
}
