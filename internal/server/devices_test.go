package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

func (r *fakeRouter) Devices(context.Context) ([]openwrt.Device, error) {
	r.reads++
	return r.devices, r.failure
}

const devicesPath = "/api/session/devices"
const deviceBody = `{"mac":"02:AB:CD:EF:12:34","note":"  书房 \ud83d\ude42  ","expectedNote":""}`

func TestDevices(t *testing.T) {
	checkSettingAuthorization(t, devicesPath, deviceBody)
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	// 保存时设备已离线, 下次上线时按规范化的 MAC 显示同一条备注.
	w := settingRequest(h, c, devicesPath, "PUT", deviceBody, nil)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"mac":"02:ab:cd:ef:12:34","note":"书房 🙂"}` || r.reads != 0 {
		t.Fatalf("save: %d %s, reads=%d", w.Code, w.Body, r.reads)
	}
	w = settingRequest(h, c, devicesPath, "GET", "", nil)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"devices":[]}` {
		t.Fatalf("offline: %d %s", w.Code, w.Body)
	}
	signal, seconds := -42, uint64(0)
	r.devices = []openwrt.Device{
		{
			MAC: "02:ab:cd:ef:12:34", Hostname: "phone", Addresses: []string{"192.168.1.2"},
			Connection: "wifi", Interface: "wlan0", SSID: "home", Signal: &signal, ConnectedSeconds: &seconds,
		},
		{MAC: "02:ab:cd:ef:12:35", Connection: "wired"},
	}
	w = settingRequest(h, c, devicesPath, "GET", "", nil)
	var got struct {
		Devices []connectedDevice `json:"devices"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Devices) != 2 {
		t.Fatalf("devices: %d %s", w.Code, w.Body)
	}
	first, second := got.Devices[0], got.Devices[1]
	if first.Note != "书房 🙂" || first.Signal == nil || *first.Signal != signal || first.ConnectedSeconds == nil || *first.ConnectedSeconds != 0 ||
		len(first.Addresses) != 1 || second.Addresses == nil || second.Note != "" || !strings.Contains(w.Body.String(), `"signal":null`) ||
		!strings.Contains(w.Body.String(), `"connectedSeconds":null`) {
		t.Fatal(w.Body)
	}
	w = settingRequest(h, c, devicesPath, "PUT", `{"mac":"02:ab:cd:ef:12:34","note":"  ","expectedNote":"书房 🙂"}`, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"note":""`) {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	r.failure = errors.New("device list unavailable")
	if w := settingRequest(h, c, devicesPath, "GET", "", nil); w.Code != 503 {
		t.Fatalf("backend: %d", w.Code)
	}
}

func TestDeviceNoteConflict(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	const mac = "02:ab:cd:ef:12:34"
	put := func(expected, note string, status int, want string) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"mac": mac, "note": note, "expectedNote": expected})
		if err != nil {
			t.Fatal(err)
		}
		w := settingRequest(h, c, devicesPath, "PUT", string(body), nil)
		var got struct{ MAC, Note string }
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.MAC != mac || got.Note != want || r.reads != 0 {
			t.Fatalf("save %q -> %q: HTTP %d %s, reads=%d", expected, note, w.Code, w.Body, r.reads)
		}
	}
	// 设备离线后也能收到最新备注. 重复提交同一目标时可直接确认成功.
	put("", "手机", 200, "手机")
	put("", "平板", 412, "手机")
	put("", " 手机 ", 200, "手机")
	put("手机", "平板", 200, "平板")
	put("手机", "", 412, "平板")
	put("手机", "客厅", 412, "平板")
	put("平板", "", 200, "")
	put("平板", "", 200, "")
	put("平板", "客厅", 412, "")
	put("", "客厅", 200, "客厅")
}

func TestDeviceNoteValidation(t *testing.T) {
	h := newHandler(t, &fakeRouter{})
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	const prefix = `{"mac":"02:ab:cd:ef:12:34","expectedNote":"","note":`
	const snapshot = `{"mac":"02:ab:cd:ef:12:34","note":"","expectedNote":`
	expected := `""`
	for _, note := range []string{`""`, `"\\ud800"`, `"�\uFFFD"`, `" ` + strings.Repeat("🙂", 64) + ` "`} {
		body := strings.Replace(prefix, `""`, expected, 1) + note + "}"
		if w := settingRequest(h, c, devicesPath, "PUT", body, nil); w.Code != 200 {
			t.Errorf("valid note %s: %d", note, w.Code)
		}
		expected = note
	}
	invalid := []string{
		`{}`, `{"note":"abc"}`, `{"mac":"02:ab:cd:ef:12:34"}`, deviceBody + `{}`,
		prefix + `null}`, prefix + `1}`, prefix + `"","note":""}`, prefix + `"","extra":true}`,
		`{"mac":"02:ab:cd:ef:12:34","note":""}`, snapshot + `null}`, snapshot + `1}`, snapshot + `"","expectedNote":""}`,
		strings.Replace(deviceBody, "note", "Note", 1), deviceBody + strings.Repeat(" ", 2048),
	}
	for _, mac := range []string{
		"00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:00:00:00:00:00",
		"02-11-22-33-44-55", "02:gg:22:33:44:55", "02:11:22:33:44", " 02:11:22:33:44:55",
	} {
		invalid = append(invalid, strings.Replace(deviceBody, "02:AB:CD:EF:12:34", mac, 1))
	}
	for _, note := range []string{`\tname`, `name\n`, `\u007f`, `\u009f`, `\u0000`, `\ud800`, `\udfff`, `\ud800\u0041`, "\xff", strings.Repeat("🙂", 65)} {
		invalid = append(invalid, prefix+`"`+note+`"}`, snapshot+`"`+note+`"}`)
	}
	for _, body := range invalid {
		if w := settingRequest(h, c, devicesPath, "PUT", body, nil); w.Code != 400 {
			t.Errorf("invalid request %q: %d", body, w.Code)
		}
	}
}
