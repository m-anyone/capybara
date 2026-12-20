package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

func dualWiFiFaults() openwrt.WiFiConfig {
	return openwrt.WiFiConfig{
		Radios: []openwrt.WiFiRadio{{ID: "radio0", Band: "2g"}, {ID: "radio1", Band: "5g"}},
		Networks: []openwrt.WiFiNetwork{{
			ID: "private-id", SSID: "private-name", Radio: "radio0", Secondary: "radio1",
			Runtime: []openwrt.WiFiBandRuntime{
				{Radio: "radio1", State: "failed", Reason: "setup_failed"},
				{Radio: "radio0", State: "running"},
			},
		}},
	}
}

func TestWiFiFaultLogReadAndWrite(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}, config: dualWiFiFaults()}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db"))).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	var out bytes.Buffer
	h.logs = diagnostics.New(&out, &out)
	if wifiRequest(h, nil, "GET", "", nil).Code != 401 ||
		wifiRequest(h, c, "GET", "", func(header http.Header) { header.Set("Origin", "http://other.invalid") }).Code != 403 ||
		strings.Contains(out.String(), "wifi.ap") {
		t.Fatal("unauthorized runtime probe")
	}
	out.Reset()
	w := wifiRequest(h, c, "GET", "", nil)
	var entry diagnostics.Entry
	if w.Code != 200 || json.Unmarshal(out.Bytes(), &entry) != nil || entry.Level != "WARN" ||
		entry.RequestID != w.Header().Get("X-Request-ID") || entry.Action != "wifi.ap_5g" || entry.Reason != "setup_failed" ||
		!strings.Contains(out.String(), "5 GHz WiFi 启动失败") {
		t.Fatal("unexpected fault", out.String())
	}
	out.Reset()
	r.config.Networks[0].Runtime[1] = openwrt.WiFiBandRuntime{Radio: "radio0", State: "failed", Reason: "private-error"}
	w = settingRequest(h, c, radioPath, "PUT", radioBody, nil)
	if w.Code != 200 || !strings.Contains(out.String(), "wifi.ap_2g") || !strings.Contains(out.String(), `"reason":"unknown"`) ||
		strings.Contains(out.String(), "wifi.ap_5g") || strings.Contains(out.String(), "private") || strings.Contains(out.String(), "radio0") {
		t.Fatal("unexpected radio update log", out.String())
	}
}

func TestWiFiFaultLogChanges(t *testing.T) {
	var l wifiFaultLog
	var out bytes.Buffer
	ctx := diagnostics.New(&out, &out).Context(t.Context())
	cfg := dualWiFiFaults()
	poll := func(want int) {
		t.Helper()
		out.Reset()
		l.record(ctx, l.started.Add(1), cfg)
		if strings.Count(out.String(), "wifi.ap_5g") != want || strings.Contains(out.String(), "private") {
			t.Fatalf("want %d new errors, got %s", want, out.String())
		}
	}
	poll(1)
	for _, state := range []string{"failed", "dfs", "starting", "unknown", "failed"} {
		cfg.Networks[0].Runtime[0].State = state
		poll(0)
	}
	cfg.Networks[0].Runtime[0].Reason = "ap_disabled"
	poll(1)
	for _, state := range []string{"running", "disabled"} {
		cfg.Networks[0].Runtime[0].State = state
		poll(0)
		cfg.Networks[0].Runtime[0].State = "failed"
		poll(1)
	}
	// 同一网卡的不同热点独立去重. 移除频段和删除热点后回收各自的记录.
	other := cfg.Networks[0]
	other.ID = "private-guest"
	cfg.Networks = append(cfg.Networks, other)
	poll(1)
	cfg.Networks[0].Secondary = ""
	cfg.Networks = cfg.Networks[:1]
	poll(0)
	if len(l.failed) != 0 {
		t.Fatal("removed band retained")
	}
}

func TestWiFiFaultLogConcurrent(t *testing.T) {
	var l wifiFaultLog
	var output bytes.Buffer
	ctx := diagnostics.New(&output, &output).Context(t.Context())
	cfg := dualWiFiFaults()
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() { l.record(ctx, l.started.Add(1), cfg) })
	}
	wg.Wait()
	// 迟到的旧快照仍显示正常, 下一次轮询应保留当前去重状态.
	l.record(ctx, 1, openwrt.WiFiConfig{})
	l.record(ctx, l.started.Add(1), cfg)
	if strings.Count(output.String(), "wifi.ap_5g") != 1 {
		t.Fatal("duplicate fault", output.String())
	}
}
