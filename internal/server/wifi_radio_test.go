package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

const (
	radioPath     = sessionPath + "/wifi-radio"
	radioRevision = "0123456789abcdef0123456789abcdef"
	radioBody     = `{"id":"radio0","revision":"` + radioRevision + `","channel":"6","htmode":"HE20","txpower":"15"}`
)

func (r *fakeRouter) SetWiFiRadio(_ context.Context, input openwrt.WiFiRadioInput) error {
	r.writes++
	r.radio = input
	return r.writeErr
}

func TestWiFiRadioAuthorization(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	for _, method := range []string{"GET", "POST", "DELETE", "PATCH", "HEAD"} {
		w := settingRequest(h, c, radioPath, method, radioBody, nil)
		if w.Code != 405 || w.Header().Get("Allow") != "PUT" {
			t.Fatalf("%s: HTTP %d", method, w.Code)
		}
	}
	for _, tc := range []struct {
		cookie *http.Cookie
		edit   func(http.Header)
		want   int
	}{
		{nil, nil, 401},
		{c, func(h http.Header) { h.Del("X-Capybara-Request") }, 403},
		{c, func(h http.Header) { h.Del("Origin") }, 403},
		{c, func(h http.Header) { h.Set("Origin", "http://another.invalid") }, 403},
		{c, func(h http.Header) { h.Set("Content-Type", "text/plain") }, 415},
	} {
		w := settingRequest(h, tc.cookie, radioPath, "PUT", radioBody, tc.edit)
		if w.Code != tc.want {
			t.Fatalf("HTTP %d, want %d", w.Code, tc.want)
		}
	}
	h.migration.Lock()
	busy := settingRequest(h, c, radioPath, "PUT", radioBody, nil)
	h.migration.Unlock()
	r.version[0]++
	stale := settingRequest(h, c, radioPath, "PUT", radioBody, nil)
	if busy.Code != 503 || stale.Code != 401 || r.reads != 0 || r.writes != 0 {
		t.Fatal("unauthorized or concurrent access to wireless config")
	}
}

func TestWiFiRadioValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	check := func(path, body string) {
		t.Helper()
		w := settingRequest(h, c, path, "PUT", body, nil)
		if w.Code != 400 || w.Body.Len() != 0 || r.writes != 0 || r.reads != 0 {
			t.Fatalf("invalid radio request: HTTP %d, reads=%d, writes=%d", w.Code, r.reads, r.writes)
		}
	}
	check(radioPath+"?channel=1", radioBody)
	for _, bad := range []string{
		"null", "[]", wifiToggle, radioBody + "{}", radioBody + strings.Repeat(" ", 1024),
		strings.Replace(radioBody, "radio0", "@wifi-device[0]", 1),
		strings.Replace(radioBody, radioRevision, "broken", 1),
		strings.Replace(radioBody, "HE20", `\ud800`, 1),
		strings.Replace(radioBody, `"id"`, `"password":"secret","id"`, 1),
		strings.Replace(radioBody, `"id"`, `"id":"radio1","\u0069d"`, 1),
	} {
		check(radioPath, bad)
	}
	for _, key := range []string{"id", "revision", "channel", "htmode", "txpower"} {
		var fields map[string]any
		if err := json.Unmarshal([]byte(radioBody), &fields); err != nil {
			t.Fatal(err)
		}
		delete(fields, key)
		missing, _ := json.Marshal(fields)
		check(radioPath, string(missing))
		for _, value := range []any{nil, 15, false} {
			fields[key] = value
			bad, _ := json.Marshal(fields)
			check(radioPath, string(bad))
		}
	}
}

func TestWiFiRadioUpdate(t *testing.T) {
	r := &wifiRouter{fakeRouter: &fakeRouter{}, password: "private-secret"}
	r.config.Radios = []openwrt.WiFiRadio{{
		ID: "radio0", Band: "2g",
		Settings: &openwrt.WiFiRadioSettings{
			Revision: "0123456789abcdef0123456789abcdea", Channel: "6", HTMode: "HE20", TXPower: "15",
			Channels: []int{1, 6, 11}, HTModes: []string{"HE20"}, Powers: []int{15}, DFS: []int{}, SSIDs: []string{"客厅"},
		},
	}}
	r.config.Networks = []openwrt.WiFiNetwork{{ID: "home", Radio: "radio0", SSID: "客厅"}}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "capybara.db"))).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	var output bytes.Buffer
	h.logs = diagnostics.New(&output, &output)
	want := openwrt.WiFiRadioInput{ID: "radio0", Revision: radioRevision, Channel: "6", HTMode: "HE20", TXPower: "15"}
	for i, body := range []string{radioBody, strings.NewReplacer(`"6"`, `"auto"`, `"15"`, `""`).Replace(radioBody)} {
		output.Reset()
		if i == 1 {
			want.Channel, want.TXPower = "auto", ""
			s := r.config.Radios[0].Settings
			s.Channel, s.TXPower = "auto", ""
		}
		w := settingRequest(h, c, radioPath, "PUT", body, nil)
		expected, _ := json.Marshal(r.config)
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" ||
			!bytes.Equal(bytes.TrimSpace(w.Body.Bytes()), expected) || r.radio != want || r.writes != i+1 {
			t.Fatalf("wrong radio update or response: HTTP %d", w.Code)
		}
		var entry diagnostics.Entry
		if json.Unmarshal(output.Bytes(), &entry) != nil || entry.Action != "wifi.radio" || entry.Status != 200 ||
			entry.RequestID == "" || entry.RequestID != w.Header().Get("X-Request-ID") ||
			strings.Contains(output.String(), radioRevision) || strings.Contains(output.String(), "客厅") {
			t.Fatal("missing radio event or sensitive payload in log")
		}
	}
}

func TestWiFiRadioFailures(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	var output bytes.Buffer
	h.logs = diagnostics.New(&output, &output)
	for cause, want := range map[error]int{
		openwrt.ErrInvalidWiFi: 400, openwrt.ErrWiFiConflict: 409, openwrt.ErrWiFiRollback: 500, errors.New("write"): 503,
	} {
		output.Reset()
		r.writeErr = fmt.Errorf("private detail: %w", cause)
		w := settingRequest(h, c, radioPath, "PUT", radioBody, nil)
		var entry diagnostics.Entry
		if w.Code != want || w.Body.Len() != 0 || strings.Contains(output.String(), "private") ||
			json.Unmarshal(output.Bytes(), &entry) != nil || entry.Action != "wifi.radio" ||
			entry.RequestID == "" || entry.RequestID != w.Header().Get("X-Request-ID") {
			t.Fatalf("unexpected write failure: HTTP %d", w.Code)
		}
	}
	r.writeErr = nil
	r.failure = errors.New("private detail")
	if w := settingRequest(h, c, radioPath, "PUT", radioBody, nil); w.Code != 503 || w.Body.Len() != 0 {
		t.Fatalf("unexpected read failure: HTTP %d", w.Code)
	}
}
