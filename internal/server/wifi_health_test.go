package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

const (
	healthPath = sessionPath + "/wifi-health"
	healthBody = `{"id":"guest","revision":"` + wifiVersion + `"}`
)

func (r *fakeRouter) WiFiHealth(_ context.Context, target openwrt.WiFiHealthTarget) (openwrt.WiFiHealth, error) {
	r.reads++
	r.wifiRef = openwrt.WiFiRef{ID: target.ID, Revision: target.Revision}
	return openwrt.WiFiHealth{Checks: []openwrt.WiFiHealthCheck{
		{Key: "dhcp", Status: "fail", Detail: "请检查 DHCP 地址池."},
	}}, r.failure
}

func TestWiFiHealthAuthorization(t *testing.T) {
	router := &fakeRouter{}
	h := newHandler(t, router).(*api)
	cookie := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	router.reads = 0
	for _, method := range []string{"GET", "PUT", "PATCH", "DELETE", "HEAD"} {
		w := settingRequest(h, cookie, healthPath, method, healthBody, archiveHeaders)
		if w.Code != 405 || w.Header().Get("Allow") != "POST" {
			t.Fatalf("%s: HTTP %d", method, w.Code)
		}
	}
	for _, tc := range []struct {
		cookie     *http.Cookie
		key, value string
		want       int
	}{
		{nil, "", "", 401},
		{cookie, "X-Capybara-Request", "", 403},
		{cookie, "Origin", "http://other.invalid", 403},
		{cookie, "Origin", "", 403},
		{cookie, "Content-Type", "text/plain", 415},
	} {
		w := settingRequest(h, tc.cookie, healthPath, "POST", healthBody, func(header http.Header) {
			archiveHeaders(header)
			if tc.key != "" {
				header.Set(tc.key, tc.value)
			}
		})
		if w.Code != tc.want {
			t.Errorf("HTTP %d, want %d", w.Code, tc.want)
		}
	}
	for _, body := range []string{
		`{}`, `{"id":"guest"}`, healthBody + "{}", healthBody + strings.Repeat(" ", 512),
		strings.Replace(healthBody, "guest", "../guest", 1),
		strings.Replace(healthBody, wifiVersion, "wrong", 1),
		strings.Replace(healthBody, `"id"`, `"id":"first","id"`, 1),
		strings.Replace(healthBody, `"id"`, `"address":"10.0.0.1","id"`, 1),
	} {
		w := settingRequest(h, cookie, healthPath, "POST", body, archiveHeaders)
		if w.Code != 400 || w.Body.Len() > 0 {
			t.Errorf("invalid request: HTTP %d", w.Code)
		}
	}
	if w := settingRequest(h, cookie, healthPath+"?gateway=192.168.1.1", "POST", healthBody, archiveHeaders); w.Code != 400 {
		t.Fatal(w.Code)
	}
	h.checkingWiFi.Store(true)
	if w := settingRequest(h, cookie, healthPath, "POST", healthBody, archiveHeaders); w.Code != 429 {
		t.Fatalf("concurrent health request: HTTP %d", w.Code)
	}
	if router.reads != 0 || router.writes != 0 {
		t.Fatal("unexpected router access")
	}
}

func TestWiFiHealthResponse(t *testing.T) {
	router := &fakeRouter{}
	h := newHandler(t, router).(*api)
	cookie := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	router.reads = 0
	var log bytes.Buffer
	h.logs = diagnostics.New(&log, &log)
	for _, tc := range []struct {
		err  error
		code int
	}{
		{openwrt.ErrWiFiConflict, 409}, {errors.New("private detail"), 503}, {nil, 200},
	} {
		log.Reset()
		router.failure = tc.err
		w := settingRequest(h, cookie, healthPath, "POST", healthBody, archiveHeaders)
		if w.Code != tc.code || h.checkingWiFi.Load() || router.writes != 0 ||
			router.wifiRef.ID != "guest" || router.wifiRef.Revision != wifiVersion {
			t.Fatalf("unexpected WiFi check, HTTP %d", w.Code)
		}
		if tc.err == nil {
			var report openwrt.WiFiHealth
			if w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &report) != nil ||
				len(report.Checks) != 1 || report.Checks[0].Status != "fail" || report.Checks[0].Key != "dhcp" {
				t.Fatal("expected diagnostic result", w.Body)
			}
		} else if w.Body.Len() > 0 {
			t.Fatal("unexpected error payload")
		}
		var entry diagnostics.Entry
		if json.Unmarshal(log.Bytes(), &entry) != nil || entry.Action != "wifi.health" ||
			strings.Contains(log.String(), "private") || strings.Contains(log.String(), "guest") || strings.Contains(log.String(), wifiVersion) {
			t.Fatalf("unexpected log: %s", log.String())
		}
	}
}
