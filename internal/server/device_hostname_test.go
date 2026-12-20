package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

const deviceHostnamePath = sessionPath + "/device-hostname"
const deviceNameMAC = "02:ab:cd:ef:12:34"

func (r *fakeRouter) DeviceHostname(_ context.Context, mac string) (openwrt.DeviceHostnameState, error) {
	r.reads++
	name := r.deviceNames[mac]
	return openwrt.DeviceHostnameState{MAC: mac, Hostname: name, Revision: openwrt.Revision([]string{mac, name})}, r.failure
}

func (r *fakeRouter) SetDeviceHostname(ctx context.Context, mac, revision, name string) (openwrt.DeviceHostnameState, error) {
	r.writes++
	if r.writeErr != nil {
		return openwrt.DeviceHostnameState{}, r.writeErr
	}
	current, err := r.DeviceHostname(ctx, mac)
	if err != nil {
		return current, err
	}
	if current.Revision != revision {
		return current, openwrt.ErrHostnameChanged
	}
	if r.deviceNames == nil {
		r.deviceNames = make(map[string]string)
	}
	r.deviceNames[mac] = name
	return r.DeviceHostname(ctx, mac)
}

func (r *fakeRouter) RecoverDeviceHostname(context.Context) error { return nil }

func TestDeviceHostname(t *testing.T) {
	r := &fakeRouter{}
	a := newHandler(t, r).(*api)
	var log bytes.Buffer
	a.logs = diagnostics.New(&log, &log)
	a.logs.SetDebug(nil, true)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	var writer planDeadlineWriter
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		writer.ResponseWriter = w
		a.ServeHTTP(&writer, req)
	})
	change := func(mac, revision, name string, status int, want string) string {
		t.Helper()
		path, method, body := deviceHostnamePath, "GET", ""
		if revision == "" {
			path += "?mac=" + strings.ToUpper(mac)
		} else {
			method = "PUT"
			body = fmt.Sprintf(`{"mac":%q,"hostname":%q,"revision":%q}`, strings.ToUpper(mac), name, revision)
		}
		earliest := time.Now().Add(60 * time.Second)
		w := settingRequest(h, c, path, method, body, nil)
		var state openwrt.DeviceHostnameState
		if w.Code != status || w.Header().Get("Content-Type") != "application/json" ||
			json.Unmarshal(w.Body.Bytes(), &state) != nil || state.MAC != mac || state.Hostname != want || !openwrt.ValidRevision(state.Revision) {
			t.Fatalf("%s %s -> %d %s", method, path, w.Code, w.Body)
		}
		if method == "PUT" && writer.deadline.Before(earliest) {
			t.Fatal("save deadline")
		}
		return state.Revision
	}
	// 两端同时打开. 其他 MAC 的编辑独立保存, 同一设备需要核对最新版本再确认.
	one, two := deviceNameMAC, "02:ab:cd:ef:12:35"
	first := change(one, "", "", 200, "")
	second := change(one, "", "", 200, "")
	other := change(two, "", "", 200, "")
	saved := change(one, first, "jupiter", 200, "jupiter")
	change(two, other, "saturn", 200, "saturn")
	current := change(one, second, "mars", 412, "jupiter")
	if current != saved {
		t.Fatal("stale revision in conflict response")
	}
	updated := change(one, current, "mars", 200, "mars")
	change(one, updated, "", 200, "")
	change(two, "", "", 200, "saturn")
	if strings.Contains(strings.ToLower(log.String()), one) || strings.Contains(log.String(), "jupiter") ||
		!strings.Contains(log.String(), "devices.hostname_read") || !strings.Contains(log.String(), `"devices.hostname"`) {
		t.Fatal("device hostname audit")
	}
}

const deviceHostnameBody = `{"mac":"02:ab:cd:ef:12:34","hostname":"jupiter","revision":"0123456789abcdef0123456789abcdef"}`

func TestDeviceHostnameValidation(t *testing.T) {
	checkSettingAuthorization(t, deviceHostnamePath, deviceHostnameBody)
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	path := deviceHostnamePath + "?mac=" + deviceNameMAC
	cross := func(header http.Header) { header.Set("Origin", "http://other.invalid") }
	if settingRequest(h, c, path, "GET", "", cross).Code != 403 || settingRequest(h, c, path, "PUT", deviceHostnameBody, nil).Code != 400 {
		t.Fatal("source or target validation")
	}
	for _, query := range []string{"", "mac=ff:ff:ff:ff:ff:ff", "mac=" + deviceNameMAC + "&mac=" + deviceNameMAC, "mac=" + deviceNameMAC + "&other=1"} {
		if w := settingRequest(h, c, deviceHostnamePath+"?"+query, "GET", "", nil); w.Code != 400 {
			t.Fatalf("query %s: %d", query, w.Code)
		}
	}
	for _, body := range []string{
		`{}`, deviceHostnameBody + strings.Repeat(" ", 1024),
		strings.Replace(deviceHostnameBody, `"hostname":"jupiter",`, "", 1),
		strings.Replace(deviceHostnameBody, `"jupiter"`, "null", 1),
		strings.Replace(deviceHostnameBody, `"jupiter"`, `"Mac.lan"`, 1),
		strings.Replace(deviceHostnameBody, `"jupiter"`, `"ignore"`, 1),
		strings.Replace(deviceHostnameBody, `"jupiter"`, `"a","hostname":"b"`, 1),
		strings.Replace(deviceHostnameBody, `,"revision"`, `,"extra"`, 1),
		strings.Replace(deviceHostnameBody, "012345", "invalid", 1),
		strings.Replace(deviceHostnameBody, deviceNameMAC, "01:11:22:33:44:55", 1),
	} {
		if w := settingRequest(h, c, deviceHostnamePath, "PUT", body, nil); w.Code != 400 {
			t.Fatalf("invalid body %.150s: %d", body, w.Code)
		}
	}
	if r.reads != 0 || r.writes != 0 {
		t.Fatal("invalid request reached router")
	}
}

func TestDeviceHostnameFailures(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	t.Cleanup(h.WaitForSetup)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for cause, want := range map[error]int{
		openwrt.ErrInvalidHostname: 400, openwrt.ErrHostConflict: 409,
		openwrt.ErrDeviceHostnameUnsupported: 422, openwrt.ErrHostsPending: 423,
		openwrt.ErrDeviceHostnameRecovery: 424, errors.New("operation failed"): 503,
	} {
		r.writeErr = fmt.Errorf("wrapped: %w", cause)
		w := settingRequest(h, c, deviceHostnamePath, "PUT", deviceHostnameBody, nil)
		if w.Code != want || w.Body.Len() != 0 {
			t.Fatalf("%v: %d %s", cause, w.Code, w.Body)
		}
		if want == 424 {
			tasks := readRecovery(t, h, c).Tasks
			if len(tasks) != 1 || tasks[0] != (recoveryTask{ID: "device-hostname", State: "waiting"}) {
				t.Fatalf("pending hostname task: %v", tasks)
			}
		}
	}
	r.failure = openwrt.ErrDeviceHostnameUnsupported
	if w := settingRequest(h, c, deviceHostnamePath+"?mac="+deviceNameMAC, "GET", "", nil); w.Code != 422 {
		t.Fatalf("unsupported lease: %d", w.Code)
	}
}
