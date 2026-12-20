package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

const (
	deviceBlocksPath  = sessionPath + "/device-blocks"
	deviceBlockBody   = `{"mac":"02:AB:CD:EF:12:34","expectedBlocked":false,"blocked":true}`
	deviceUnblockBody = `{"mac":"02:ab:cd:ef:12:34","expectedBlocked":true,"blocked":false}`
)

func (r *fakeRouter) DeviceBlocks(context.Context) ([]openwrt.DeviceBlock, error) {
	r.reads++
	return r.blocked, r.failure
}

func (r *fakeRouter) SetDeviceBlocked(_ context.Context, device openwrt.DeviceBlock, expected, blocked bool) ([]openwrt.DeviceBlock, error) {
	r.writes++
	if r.writeErr != nil {
		return nil, r.writeErr
	}
	i := slices.IndexFunc(r.blocked, func(row openwrt.DeviceBlock) bool { return row.MAC == device.MAC })
	if (i >= 0) != expected || expected && r.blocked[i].Note != device.Note {
		return r.blocked, openwrt.ErrDeviceBlockChanged
	}
	if blocked {
		r.blocked = append(r.blocked, device)
	} else {
		r.blocked = slices.Delete(r.blocked, i, i+1)
	}
	return r.blocked, nil
}

func TestDeviceBlocks(t *testing.T) {
	r := &fakeRouter{}
	a := newHandler(t, r).(*api)
	var logs bytes.Buffer
	a.logs = diagnostics.New(&logs, &logs)
	a.logs.SetDebug(nil, true)
	c := request(a, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	phone := openwrt.DeviceBlock{MAC: "02:ab:cd:ef:12:34", Note: "陌生设备 🙂"}
	laptop := openwrt.DeviceBlock{MAC: "02:ab:cd:ef:12:35"}
	if err := a.db.SetDeviceNote(t.Context(), phone.MAC, "", "书房"); err != nil {
		t.Fatal(err)
	}
	check := func(body string, status int, want ...openwrt.DeviceBlock) {
		t.Helper()
		var writer planDeadlineWriter
		h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			writer.ResponseWriter = w
			a.ServeHTTP(&writer, req)
		})
		method := "GET"
		if body != "" {
			method = "PUT"
		}
		earliest := time.Now().Add(90 * time.Second)
		w := settingRequest(h, c, deviceBlocksPath, method, body, nil)
		var got struct{ Devices []openwrt.DeviceBlock }
		if w.Code != status || w.Header().Get("Content-Type") != "application/json" || strings.Count(w.Body.String(), `"note":`) != len(want) ||
			json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Devices == nil || !slices.Equal(got.Devices, want) {
			t.Fatalf("%s %s: %d %s", method, body, w.Code, w.Body)
		}
		if method == "PUT" && writer.deadline.Before(earliest) {
			t.Fatal("missing WiFi write deadline")
		}
	}

	// 两端读到空名单. 其他 MAC 可以独立拉黑, 同一设备需用冲突响应中的新值再次确认.
	check("", 200)
	check("", 200)
	block := strings.TrimSuffix(deviceBlockBody, "}") + `,"note":"  陌生设备 \ud83d\ude42  "}`
	unblock := strings.TrimSuffix(deviceUnblockBody, "}") + `,"expectedNote":"陌生设备 🙂"}`
	check(block, 200, phone)
	check(strings.Replace(deviceBlockBody, ":34", ":35", 1), 200, phone, laptop)
	check(deviceBlockBody, 412, phone, laptop)
	check("", 200, phone, laptop)
	check(deviceUnblockBody, 412, phone, laptop)
	check(unblock, 200, laptop)
	check(unblock, 412, laptop)
	check(strings.Replace(deviceUnblockBody, ":34", ":35", 1), 200)
	check("", 200)

	// 另一端重新拉黑了同一设备. 旧弹窗应保留新记录, 核对最新备注后可取消.
	updated := openwrt.DeviceBlock{MAC: phone.MAC, Note: "临时访客"}
	check(strings.TrimSuffix(deviceBlockBody, "}")+`,"note":"临时访客"}`, 200, updated)
	check(unblock, 412, updated)
	check(strings.Replace(unblock, phone.Note, updated.Note, 1), 200)
	check(deviceBlockBody, 200, openwrt.DeviceBlock{MAC: phone.MAC})
	check(deviceUnblockBody, 200)
	if r.reads != 4 || r.writes != 12 {
		t.Fatalf("reads=%d writes=%d", r.reads, r.writes)
	}
	if notes, err := a.db.DeviceNotes(t.Context(), []string{phone.MAC}); err != nil || notes[phone.MAC] != "书房" {
		t.Fatalf("regular note changed: %v %v", notes, err)
	}
	log := strings.ToLower(logs.String())
	if strings.Contains(log, phone.MAC) || strings.Contains(log, "陌生设备") || strings.Contains(log, updated.Note) ||
		!strings.Contains(log, `"devices.blocks"`) || !strings.Contains(log, `"devices.block"`) || !strings.Contains(log, `"devices.unblock"`) {
		t.Fatal("device block audit")
	}
}

func TestDeviceBlockNotes(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct{ body, field, other string }{
		{deviceBlockBody, "note", "expectedNote"},
		{deviceUnblockBody, "expectedNote", "note"},
	} {
		start := strings.TrimSuffix(tc.body, "}") + ","
		key := fmt.Sprintf("%q:", tc.field)
		for _, field := range []string{
			key + "null", key + "1", key + `"\ud800"`, key + `"\n"`, key + `"` + "\xff" + `"`,
			key + `"` + strings.Repeat("🙂", 65) + `"`,
			key + `"",` + key + `""`, fmt.Sprintf(`%q:""`, tc.other),
			key + `"",` + fmt.Sprintf(`%q:""`, tc.other),
		} {
			if w := settingRequest(h, c, deviceBlocksPath, "PUT", start+field+"}", nil); w.Code != 400 || r.writes != 0 {
				t.Fatalf("accepted %.80q: HTTP %d, writes=%d", field, w.Code, r.writes)
			}
		}
	}
	for _, note := range []string{"", strings.Repeat(`\ud83d\ude42`, 64)} {
		block := strings.TrimSuffix(deviceBlockBody, "}") + `,"note":"` + note + `"}`
		unblock := strings.TrimSuffix(deviceUnblockBody, "}") + `,"expectedNote":"` + note + `"}`
		for _, body := range []string{block, unblock} {
			if w := settingRequest(h, c, deviceBlocksPath, "PUT", body, nil); w.Code != 200 {
				t.Fatalf("valid note %.80q: HTTP %d", body, w.Code)
			}
		}
	}
}

func TestDeviceBlocksValidation(t *testing.T) {
	checkSettingAuthorization(t, deviceBlocksPath, deviceBlockBody)
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	for _, method := range []string{"GET", "PUT"} {
		cross := func(header http.Header) { header.Set("Sec-Fetch-Site", "cross-site") }
		if w := settingRequest(h, c, deviceBlocksPath, method, deviceBlockBody, cross); w.Code != 403 {
			t.Errorf("cross-site %s: %d", method, w.Code)
		}
		if w := settingRequest(h, c, deviceBlocksPath+"?mac=02:ab:cd:ef:12:35", method, deviceBlockBody, nil); w.Code != 400 {
			t.Errorf("query %s: %d", method, w.Code)
		}
	}
	for _, body := range []string{
		`{}`, deviceBlockBody + `{}`, deviceBlockBody + strings.Repeat(" ", 1024),
		strings.Replace(deviceBlockBody, "02:AB", "01:AB", 1),
		strings.Replace(deviceBlockBody, `"expectedBlocked":false,`, "", 1),
		strings.Replace(deviceBlockBody, `,"blocked":true`, "", 1),
		strings.Replace(deviceBlockBody, "false", "null", 1),
		strings.Replace(deviceBlockBody, "true", "null", 1),
		strings.Replace(deviceBlockBody, "true", "false", 1),
		strings.Replace(deviceBlockBody, "false", "true", 1),
		strings.Replace(deviceBlockBody, "true", "1", 1),
		strings.Replace(deviceBlockBody, "true", `true,"blocked":false`, 1),
		strings.Replace(deviceBlockBody, "true", `true,"unknown":false`, 1),
	} {
		if w := settingRequest(h, c, deviceBlocksPath, "PUT", body, nil); w.Code != 400 {
			t.Errorf("invalid %.120q: %d", body, w.Code)
		}
	}
	h.activity.Lock()
	w := settingRequest(h, c, deviceBlocksPath, "PUT", deviceBlockBody, nil)
	h.activity.Unlock()
	if w.Code != 503 || r.reads != 0 || r.writes != 0 {
		t.Fatalf("exclusive change: HTTP %d, reads=%d writes=%d", w.Code, r.reads, r.writes)
	}
}

func TestDeviceBlocksFailures(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	t.Cleanup(h.WaitForSetup)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		err    error
		want   int
		reason string
	}{
		{openwrt.ErrInvalidWiFi, 400, "invalid"},
		{openwrt.ErrDeviceBlockUnsupported, 422, "mac_filter"},
		{openwrt.ErrWiFiConflict, 409, "conflict"},
		{openwrt.ErrWiFiEditPending, 424, "config_changed"},
		{openwrt.ErrWiFiRollback, 500, "rollback"},
		{errors.New("failed"), 503, "unavailable"},
	} {
		r.writeErr = fmt.Errorf("private: %w", tc.err)
		w := settingRequest(h, c, deviceBlocksPath, "PUT", deviceUnblockBody, nil)
		if w.Code != tc.want || w.Body.Len() > 0 || failureReason("devices.unblock", w.Code) != tc.reason {
			t.Fatalf("%v: %d %s", tc.err, w.Code, w.Body)
		}
		if tc.want == 422 || tc.want == 503 {
			r.failure = r.writeErr
			w = settingRequest(h, c, deviceBlocksPath, "GET", "", nil)
			if w.Code != tc.want || w.Body.Len() > 0 {
				t.Fatalf("GET %v: %d %s", tc.err, w.Code, w.Body)
			}
		}
	}
}

func TestDeviceBlocksPendingCleanup(t *testing.T) {
	// 提交前恢复旧操作后, 本次请求即使遇到冲突, 仍要为待清理的记录安排重试.
	for _, status := range []int{200, 412, 422} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			r := &fakeRouter{}
			h := newHandler(t, r).(*api)
			t.Cleanup(h.WaitForSetup)
			c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
			h.runtime.WiFiRecoveryStatus = func() openwrt.WiFiRecovery { return openwrt.WiFiRetry }
			h.runtime.RetryWiFi = func(context.Context) bool { return false }
			switch status {
			case 412:
				r.blocked = []openwrt.DeviceBlock{{MAC: "02:ab:cd:ef:12:34"}}
			case 422:
				r.writeErr = openwrt.ErrDeviceBlockUnsupported
			}
			w := settingRequest(h, c, deviceBlocksPath, "PUT", deviceBlockBody, nil)
			tasks := readRecovery(t, h, c).Tasks
			if w.Code != status || !slices.Equal(tasks, []recoveryTask{{ID: "wifi", State: "waiting"}}) {
				t.Fatalf("HTTP %d: %v", w.Code, tasks)
			}
		})
	}
}
