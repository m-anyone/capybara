package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

const hostsPath = "/api/session/hosts"
const hostsBody = `{"hosts":[{"ip":"192.168.1.1","name":"Router.LAN."},{"name":"router.lan","ip":"2001:db8:0::1"}]}`

func (r *fakeRouter) Hosts(context.Context) ([]openwrt.Host, error) {
	return r.hosts, r.failure
}

func (r *fakeRouter) SetHosts(_ context.Context, records []openwrt.Host) error {
	r.writes++
	if r.writeErr != nil {
		return r.writeErr
	}
	r.hosts = records
	return nil
}

func TestHostsAuthorization(t *testing.T) {
	checkSettingAuthorization(t, hostsPath, hostsBody)
}

func TestHostsLifecycle(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	check := func(method, body, want string) {
		t.Helper()
		got := settingRequest(h, c, hostsPath, method, body, nil)
		if got.Code != 200 || got.Header().Get("Content-Type") != "application/json" ||
			len(got.Result().Cookies()) != 0 || strings.TrimSpace(got.Body.String()) != want {
			t.Fatalf("%s: %d %s", method, got.Code, got.Body)
		}
	}
	const empty = `{"hosts":[]}`
	const saved = `{"hosts":[{"name":"router.lan","ip":"192.168.1.1"},{"name":"router.lan","ip":"2001:db8::1"}]}`
	check("GET", "", empty)
	check("PUT", hostsBody, saved)
	check("GET", "", saved)
	check("PUT", empty, empty)
	check("GET", "", empty)
	if r.writes != 2 || r.hosts == nil || len(r.hosts) != 0 {
		t.Fatal("expected two writes and explicit empty list")
	}
}

func TestHostsValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, body := range []string{
		"null", "{}", "[]", `{"Hosts":[]}`, `{"hosts":null}`, `{"hosts":"[]"}`, `{"hosts":{}}`,
		`{"hosts":[],"hosts":[]}`, `{"hosts":[],"extra":true}`, `{"hosts":[null]}`, `{"hosts":[{}]}`,
		`{"hosts":[{"name":"router"}]}`, `{"hosts":[{"ip":"::"}]}`, `{"hosts":[{"Name":"router","ip":"::"}]}`,
		`{"hosts":[{"name":"router","ip":"::","other":true}]}`, `{"hosts":[{"ip":"::","ip":"::","name":"router"}]}`,
		`{"hosts":[{"name":"router","name":"router","ip":"::"}]}`, `{"hosts":[{"name":"x","ip":null}]}`,
		`{"hosts":[{"name":"*.local","ip":"::"}]}`, `{"hosts":[{"name":"x","ip":"::/0"}]}`,
		`{"hosts":[{"name":"x","ip":"::"},{"name":"X.","ip":"::1"}]}`,
		hostsBody + "{}", hostsBody + strings.Repeat(" ", 96<<10),
	} {
		got := settingRequest(h, c, hostsPath, "PUT", body, nil)
		if got.Code != 400 || r.writes != 0 {
			t.Fatalf("unexpected HTTP %d and %d writes for %.96q", got.Code, r.writes, body)
		}
	}
	var rows []string
	for i := 0; i < 257; i++ {
		rows = append(rows, fmt.Sprintf(`{"name":"router%d","ip":"::"}`, i))
	}
	for size, want := range map[int]int{256: 200, 257: 400} {
		body := `{"hosts":[` + strings.Join(rows[:size], ",") + "]}"
		if got := settingRequest(h, c, hostsPath, "PUT", body, nil); got.Code != want {
			t.Fatalf("size %d: HTTP %d, want %d", size, got.Code, want)
		}
	}
}

func TestHostsFailures(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		method string
		cause  *error
		err    error
		want   int
	}{
		{"PUT", &r.writeErr, openwrt.ErrInvalidHosts, 400},
		{"PUT", &r.writeErr, fmt.Errorf("wrapped: %w", openwrt.ErrHostConflict), 409},
		{"PUT", &r.writeErr, errors.New("write failed"), 503},
		{"GET", &r.failure, errors.New("read failed"), 503},
	} {
		*tc.cause = tc.err
		got := settingRequest(h, c, hostsPath, tc.method, hostsBody, nil)
		*tc.cause = nil
		if got.Code != tc.want || got.Body.Len() != 0 || len(r.hosts) != 0 {
			t.Fatalf("%s: %d %s", tc.method, got.Code, got.Body)
		}
	}
}
