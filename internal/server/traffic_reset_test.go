package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/store"
	"capybara/internal/traffic"
)

const (
	resetPath = sessionPath + "/traffic-reset"
	peerMAC   = "02:ab:cd:ef:12:35"
)

var resetBody = resetPayload(openwrt.Revision([]any{trafficMAC, store.TrafficReset{}}))

func resetPayload(revision string) string {
	return `{"mac":"02:AB:CD:EF:12:34","revision":"` + revision + `"}`
}

func resetRequest(h http.Handler, c *http.Cookie, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", resetPath, strings.NewReader(body))
	req.Header.Set("Origin", "http://example.com")
	req.Header.Set("X-Capybara-Request", "1")
	req.Header.Set("X-Capybara-Confirm", "reset-device-traffic")
	req.Header.Set("Content-Type", "application/json")
	if c != nil {
		req.AddCookie(c)
	}
	if edit != nil {
		edit(req)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestTrafficResetAuthorization(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if w := settingRequest(h, c, resetPath, "DELETE", "", nil); w.Code != 405 || w.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("allowed methods: %d %v", w.Code, w.Header())
	}
	for _, tc := range []struct {
		cookie *http.Cookie
		edit   func(*http.Request)
		want   int
	}{
		{nil, nil, 401},
		{c, func(r *http.Request) { r.Header.Del("Origin") }, 403},
		{c, func(r *http.Request) { r.Header.Set("Origin", "http://other.invalid") }, 403},
		{c, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{c, func(r *http.Request) { r.Header.Del("X-Capybara-Request") }, 403},
		{c, func(r *http.Request) { r.Header.Del("X-Capybara-Confirm") }, 403},
		{c, func(r *http.Request) { r.Header.Set("X-Capybara-Confirm", "1") }, 403},
		{c, func(r *http.Request) { r.Header.Add("X-Capybara-Confirm", "other") }, 403},
		{c, func(r *http.Request) { r.URL.RawQuery = "mac=" + peerMAC }, 400},
		{c, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
	} {
		if got := resetRequest(h, tc.cookie, resetBody, tc.edit); got.Code != tc.want {
			t.Fatalf("authorization: got %d want %d", got.Code, tc.want)
		}
	}
	for _, body := range []string{
		"", "{}", `{"mac":"02:AB:CD:EF:12:34"}`, resetPayload("invalid"), resetBody + "{}", strings.Repeat(" ", 256) + resetBody,
		`{"mac":null}`, `{"mac":"00:00:00:00:00:00"}`, `{"mac":"01:ab:cd:ef:12:34"}`,
		`{"mac":"02:ab:cd:ef:12:34","mac":"02:ab:cd:ef:12:35"}`,
		`{"mac":"02:ab:cd:ef:12:34","all":true}`,
	} {
		if w := resetRequest(h, c, body, nil); w.Code != 400 {
			t.Fatalf("invalid body %q: %d", body, w.Code)
		}
	}
	r.version[0]++
	if w := resetRequest(h, c, resetBody, nil); w.Code != 401 {
		t.Fatal("stale session", w.Code)
	}
	if rows, err := h.db.TrafficResets(t.Context()); err != nil || len(rows) != 0 {
		t.Fatalf("unexpected reset: %v %v", rows, err)
	}
}

type resetRouter struct {
	*fakeRouter
	live       openwrt.Traffic
	liveErr    error
	duringRead func()
	commitErr  error
	commits    int
}

func (r *resetRouter) CommitTraffic(_ context.Context, day, mac string, sample openwrt.Traffic) error {
	r.commits++
	if day != "2026-12-18" || mac != trafficMAC || sample != r.live {
		return errors.New("unexpected device checkpoint")
	}
	return r.commitErr
}

func (r *resetRouter) TrafficDay(_ context.Context, day string) (map[string]openwrt.Traffic, error) {
	if day != "" {
		return map[string]openwrt.Traffic{trafficMAC: {Upload: 100}, peerMAC: {Download: 200}}, nil
	}
	if r.duringRead != nil {
		r.duringRead()
	}
	return map[string]openwrt.Traffic{trafficMAC: r.live, peerMAC: {Download: 7}}, r.liveErr
}

func TestTrafficResetIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &resetRouter{fakeRouter: &fakeRouter{}, live: openwrt.Traffic{Upload: 10, Download: 20}}
		db := openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db"))
		h := New(r, fstest.MapFS{}, db).(*api)
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		// 模拟重置采样时再次点击和请求重启. 两者均应立即返回忙碌状态.
		r.duringRead = func() {
			r.duringRead = nil
			if got := resetRequest(h, c, resetBody, nil); got.Code != 503 {
				t.Fatal("overlapping reset", got.Code)
			}
			assertBusy(t, h, c)
		}
		w := resetRequest(h, c, resetBody, func(req *http.Request) {
			req.Header.Set("Origin", "null")
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		})
		if w.Code != 204 || w.Body.Len() != 0 || r.duringRead != nil {
			t.Fatal("reset", w.Code, w.Body)
		}
		saved, err := db.TrafficResets(t.Context())
		baseline := saved[trafficMAC]
		if err != nil || len(saved) != 1 || baseline.At <= 0 || baseline.Upload != 10 || baseline.Download != 20 {
			t.Fatalf("reset baseline: %v %v", saved, err)
		}

		// 新服务实例重用已有数据库, 后续请求只抵扣目标设备的基准.
		h = New(r, fstest.MapFS{}, db).(*api)
		initial := readDeviceTraffic(t, h, c)
		if initial.ResetAt == nil || initial.ResetAt.Unix() != baseline.At || initial.Totals[0] != (openwrt.Traffic{}) {
			t.Fatalf("reset report: %+v", initial)
		}
		r.live = openwrt.Traffic{Upload: 14, Download: 29}
		next := readDeviceTraffic(t, h, c)
		for i, period := range next.Totals {
			if next.States[i] != "ready" || period != (openwrt.Traffic{Upload: 4, Download: 9}) {
				t.Fatalf("period %d: %+v", i, next)
			}
		}
		// 同日已重置设备可直接返回增量, 另一台设备首次查询时才需要汇总历史.
		for attempt := range 2 {
			other := settingRequest(h, c, trafficPath+"?mac="+peerMAC, "GET", "", nil)
			var peer traffic.Report
			if other.Code != 200 || json.Unmarshal(other.Body.Bytes(), &peer) != nil || peer.MAC != peerMAC ||
				peer.ResetAt != nil || peer.Totals[0].Download != 7 ||
				(attempt == 1 && (peer.States[4] != "ready" || peer.Totals[4].Download != 207)) {
				t.Fatalf("other device: %d %s", other.Code, other.Body)
			}
			synctest.Wait()
		}
	})
}

func TestTrafficResetDamagedSample(t *testing.T) {
	r := &resetRouter{fakeRouter: &fakeRouter{}, liveErr: openwrt.ErrInvalidTrafficSample}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db"))).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	if w := resetRequest(h, c, resetBody, nil); w.Code != http.StatusAccepted {
		t.Fatal(w.Code)
	}
	if pending, err := h.db.TrafficReset(t.Context(), trafficMAC); err != nil || !pending.Pending || r.commits != 0 {
		t.Fatal(pending, err)
	}
	r.liveErr = nil
	// 暂存的重置只能在系统空闲时由已登录的同源查询完成.
	query := func(edit func(http.Header), want, commits int) {
		t.Helper()
		got := settingRequest(h, c, trafficPath+trafficQuery, "GET", "", edit)
		if got.Code != want || r.commits != commits {
			t.Fatalf("status=%d commits=%d", got.Code, r.commits)
		}
	}
	query(func(h http.Header) { h.Set("Sec-Fetch-Site", "cross-site") }, 403, 0)
	h.migration.Lock()
	query(nil, 507, 0)
	h.migration.Unlock()
	// 采样通过后, 运行配置仍可能在落盘前发生变化. 保留待确认的重置.
	r.commitErr = openwrt.ErrNLBWMismatch
	query(nil, 412, 1)
	r.commitErr = errors.New("storage busy")
	query(nil, 507, 2)
	if pending, err := h.db.TrafficReset(t.Context(), trafficMAC); err != nil || !pending.Pending {
		t.Fatal(pending, err)
	}
	r.commitErr = nil
	check := func(up, down, wantUp, wantDown uint64) {
		t.Helper()
		r.live = openwrt.Traffic{Upload: up, Download: down}
		got := settingRequest(h, c, trafficPath+trafficQuery, "GET", "", nil)
		var report traffic.Report
		if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &report) != nil || report.ResetAt == nil {
			t.Fatal(got.Code, got.Body)
		}
		for i, value := range report.Totals {
			if report.States[i] != "ready" || value.Upload != wantUp || value.Download != wantDown {
				t.Fatal(report)
			}
		}
	}
	// 第一份完整样本建立计数起点. 单向计数回退后, 后续增长仍按新起点计量.
	check(90, 120, 0, 0)
	check(93, 130, 3, 10)
	check(1, 140, 0, 20)
	check(91, 160, 90, 40)
	if row, err := h.db.TrafficReset(t.Context(), trafficMAC); err != nil || row.Pending || row.Upload != 1 || row.Download != 120 || r.commits != 3 {
		t.Fatal(row, err)
	}
}

type unavailableResetStore struct{ *store.Store }

func (unavailableResetStore) SetTrafficReset(context.Context, string, store.TrafficReset) error {
	return errors.New("private storage failure")
}

func TestTrafficResetRetry(t *testing.T) {
	r := &resetRouter{fakeRouter: &fakeRouter{}, live: openwrt.Traffic{Upload: 12}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db"))).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	var out bytes.Buffer
	h.logs = diagnostics.New(&out, &out)
	check := func(want int, reason string) {
		t.Helper()
		version := readResetRevision(t, h, c, trafficMAC)
		out.Reset()
		w := resetRequest(h, c, resetPayload(version), nil)
		if w.Code != want || w.Body.Len() != 0 || !strings.Contains(out.String(), `"action":"traffic.reset"`) ||
			strings.Contains(strings.ToLower(out.String()), trafficMAC) || strings.Contains(out.String(), "private") ||
			(reason != "" && !strings.Contains(out.String(), `"reason":"`+reason+`"`)) {
			t.Fatalf("reset: %d want %d, logs=%s", w.Code, want, out.String())
		}
	}
	check(204, "")
	r.live.Upload = 25
	r.zone = "monthly"
	check(409, "daily")
	r.zone = ""
	r.failure = openwrt.ErrNLBWMismatch
	check(412, "traffic_mismatch")
	r.failure = openwrt.ErrNLBWMissing
	check(424, "not_installed")
	r.failure = openwrt.ErrNLBWStopped
	check(502, "stopped")
	r.failure = nil
	r.liveErr = errors.New("private sample error")
	check(503, "unavailable")
	r.liveErr = nil
	r.commitErr = openwrt.ErrNLBWMismatch
	check(412, "traffic_mismatch")
	r.commitErr = errors.New("private checkpoint error")
	check(507, "traffic_checkpoint")
	r.commitErr = nil
	h.traffic.Resets = unavailableResetStore{h.db}
	check(500, "database")
	if saved, err := h.db.TrafficReset(t.Context(), trafficMAC); err != nil || saved.Upload != 12 {
		t.Fatal("lost previous baseline", saved, err)
	}
	h.traffic.Resets = h.db
	check(204, "")
	if saved, err := h.db.TrafficReset(t.Context(), trafficMAC); err != nil || saved.Upload != 25 {
		t.Fatal("retry", saved, err)
	}
}
