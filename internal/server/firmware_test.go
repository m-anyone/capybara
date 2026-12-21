package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"capybara/internal/firmware"
	"capybara/internal/openwrt"
)

const firmwarePath = sessionPath + "/firmware"

type fakeFirmware struct {
	device    firmware.Device
	newest    string
	fail      string
	calls     []string
	started   chan struct{}
	resume    chan struct{}
	discarded int
}

func (f *fakeFirmware) call(action string) error {
	f.calls = append(f.calls, action)
	if f.fail == action {
		return errors.New("private command output")
	}
	return nil
}

func (f *fakeFirmware) Inspect(context.Context) (firmware.Device, error) {
	if f.fail == "inspect" {
		return firmware.Device{}, errors.New("private command output")
	}
	return f.device, nil
}

func (f *fakeFirmware) Latest(context.Context, firmware.Device) (string, error) {
	return f.newest, f.call("check")
}

func (f *fakeFirmware) Setup(context.Context, firmware.Device) error {
	if err := f.call("setup"); err != nil {
		return err
	}
	if f.fail == "missing" {
		return nil
	}
	f.device.NeedsSetup = false
	f.device.Identity += "-owut"
	return nil
}

func (f *fakeFirmware) Download(ctx context.Context, d firmware.Device, version string, emit func(firmware.Progress)) (firmware.Image, error) {
	if err := f.call("download"); err != nil {
		return firmware.Image{}, err
	}
	ahead := 12
	emit(firmware.Progress{QueueAhead: &ahead})
	if f.started != nil {
		close(f.started)
		select {
		case <-ctx.Done():
			return firmware.Image{}, ctx.Err()
		case <-f.resume:
		}
	}
	if f.fail == "mismatch" {
		version = d.Current
	}
	emit(firmware.Progress{Size: 120})
	return firmware.Image{Version: version, Size: 240}, nil
}

func (f *fakeFirmware) Install(_ context.Context, d firmware.Device, image firmware.Image) error {
	if d != f.device || image.Version != f.newest || image.Size != 240 {
		return errors.New("invalid device or image")
	}
	return f.call("install")
}

func (f *fakeFirmware) Cleanup(firmware.Image) { f.discarded++ }

type firmwareFixture struct {
	*api
	t      *testing.T
	cookie *http.Cookie
	client *fakeFirmware
}

func newFirmware(t *testing.T) *firmwareFixture {
	t.Helper()
	isolateRebootGuard(t)
	h := newHandler(t, &fakeRouter{}).(*api)
	t.Cleanup(h.WaitForSetup)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	client := &fakeFirmware{device: firmware.Device{Current: "25.12.1", Identity: "private-device"}, newest: "25.12.2"}
	h.runtime.Firmware = client
	return &firmwareFixture{h, t, c, client}
}

func firmwareHeaders(h http.Header) {
	h.Set("Origin", "http://example.com")
	h.Set("Content-Type", "application/json")
	h.Set("X-Capybara-Request", "1")
}

func (f *firmwareFixture) post(action string, s firmwareStatus, want int) *httptest.ResponseRecorder {
	f.t.Helper()
	body := fmt.Sprintf(`{"action":%q,"expected":%q}`, action, s.Revision)
	w := settingRequest(f, f.cookie, firmwarePath, "POST", body, firmwareHeaders)
	if w.Code != want {
		f.t.Fatalf("%s from %s: got %d want %d", action, s.State, w.Code, want)
	}
	return w
}

func (f *firmwareFixture) read(state string) firmwareStatus {
	f.t.Helper()
	w := settingRequest(f, f.cookie, firmwarePath, "GET", "", nil)
	var s firmwareStatus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil || !openwrt.ValidRevision(s.Revision) ||
		s.State != state || strings.Contains(w.Body.String(), "private") {
		f.t.Fatalf("expected %s, got %d %s", state, w.Code, w.Body)
	}
	return s
}

func (f *firmwareFixture) run(action string, from firmwareStatus, state string) firmwareStatus {
	f.t.Helper()
	w := f.post(action, from, 202)
	var pending firmwareStatus
	expected := map[string]string{"check": "checking", "setup": "installingTool", "download": "downloading", "install": "installing"}
	if json.Unmarshal(w.Body.Bytes(), &pending) != nil || pending.Revision == from.Revision || pending.State != expected[action] {
		f.t.Fatalf("unexpected response: %s", w.Body)
	}
	f.firmware.mu.Lock()
	done := f.firmware.done
	f.firmware.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			f.t.Fatal("firmware action hung")
		}
	}
	s := f.read(state)
	if s.Revision == pending.Revision || (state == "failed") != (s.Reason != "") {
		f.t.Fatalf("unexpected final state: %+v", s)
	}
	return s
}

func TestFirmwareAuthorization(t *testing.T) {
	f := newFirmware(t)
	idle := f.read("idle")
	for _, action := range []string{"", "check", "setup", "download", "install"} {
		method, body := "GET", ""
		if action != "" {
			method, body = "POST", fmt.Sprintf(`{"action":%q,"expected":%q}`, action, idle.Revision)
		}
		w := settingRequest(f, nil, firmwarePath, method, body, firmwareHeaders)
		if w.Code != 401 {
			t.Fatal(action, w.Code)
		}
		w = settingRequest(f, f.cookie, firmwarePath, method, body, func(h http.Header) {
			firmwareHeaders(h)
			h.Set("Origin", "https://other.example.com")
		})
		if w.Code != 403 {
			t.Fatal(action, w.Code)
		}
		if action != "" && settingRequest(f, f.cookie, firmwarePath, method, body, nil).Code != 403 {
			t.Fatal("accepted missing write header")
		}
	}
	for _, body := range []string{`{}`, `{"action":"check"}`, `{"action":"setup","expected":null}`,
		`{"action":"install","expected":"bad"}`, `{"action":"download","expected":"` + idle.Revision + `","url":"https://example.com"}`,
		`{"action":"check","expected":"` + idle.Revision + `","action":"setup"}`} {
		if w := settingRequest(f, f.cookie, firmwarePath, "POST", body, firmwareHeaders); w.Code != 400 {
			t.Fatal(body, w.Code)
		}
	}
	if settingRequest(f, f.cookie, firmwarePath+"?url=bad", "GET", "", nil).Code != 400 ||
		settingRequest(f, f.cookie, firmwarePath, "GET", "{}", nil).Code != 400 ||
		settingRequest(f, f.cookie, firmwarePath, "PUT", "", nil).Code != 405 {
		t.Fatal("accepted query, body or method")
	}
	f.post("reboot", idle, 400)
	for _, action := range []string{"setup", "download", "install"} {
		f.post(action, idle, 412)
	}
	if idle != f.read("idle") || len(f.client.calls) != 0 {
		t.Fatal("unexpected mutation")
	}
}

func TestFirmwareAvailability(t *testing.T) {
	f := newFirmware(t)
	f.client.device.Unsupported = "系统版本待核对"
	s := f.read("unsupported")
	if s.Reason != f.client.device.Unsupported || s.Current != f.client.device.Current {
		t.Fatal(s)
	}
	f.post("check", s, 422)
	f.client.device.Unsupported = ""
	f.client.newest = f.client.device.Current
	s = f.run("check", f.read("idle"), "current")
	f.post("download", s, 412)
	f.post("setup", s, 412)
	f.post("install", s, 412)
	f.client.newest = "25.12.2"
	available := f.run("check", s, "available")
	f.post("setup", available, 412)
	if available.Latest != f.client.newest || available.NeedsSetup || strings.Join(f.client.calls, ",") != "check,check" {
		t.Fatal(available, f.client.calls)
	}
}

func TestFirmwareInspectFailures(t *testing.T) {
	f := newFirmware(t)
	f.client.device.NeedsSetup = true
	s := f.run("check", f.read("idle"), "available")
	f.client.fail = "inspect"
	if w := settingRequest(f, f.cookie, firmwarePath, "GET", "", nil); w.Code != 503 || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, w.Body)
	}
	f.post("setup", s, 503)
	f.client.fail = "missing"
	if f.read("available") != s || len(f.client.calls) != 1 {
		t.Fatal("probe failure changed the task")
	}
	// 包管理器成功退出后仍需核对 owut 已就绪.
	f.run("setup", s, "failed")
	f.client.device.Identity = "refreshed-packages"
	s = f.read("failed")
	if !s.NeedsSetup || s.Reason == "" {
		t.Fatal(s)
	}
	f.post("download", s, 412)
}
