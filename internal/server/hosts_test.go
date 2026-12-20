package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

const hostsPath = "/api/session/hosts"

var emptyHostsRevision = openwrt.HostsRevision(nil)
var hostsBody = hostPayload(`[{"ip":"192.168.1.1","name":"Router.LAN."},{"name":"router.lan","ip":"2001:db8:0::1"}]`, emptyHostsRevision)

func hostPayload(rows, revision string) string {
	return fmt.Sprintf(`{"hosts":%s,"revision":%q}`, rows, revision)
}

func (r *fakeRouter) Hosts(context.Context) ([]openwrt.Host, error) {
	return r.hosts, r.failure
}

func (r *fakeRouter) SetHosts(_ context.Context, revision string, records []openwrt.Host) error {
	if slices.Equal(records, r.hosts) {
		return nil
	}
	if revision != openwrt.HostsRevision(r.hosts) {
		return openwrt.ErrHostsChanged
	}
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
	empty := hostPayload("[]", emptyHostsRevision)
	revision := openwrt.HostsRevision([]openwrt.Host{{Name: "router.lan", IP: "192.168.1.1"}, {Name: "router.lan", IP: "2001:db8::1"}})
	saved := hostPayload(`[{"name":"router.lan","ip":"192.168.1.1"},{"name":"router.lan","ip":"2001:db8::1"}]`, revision)
	check("GET", "", empty)
	check("PUT", hostsBody, saved)
	check("PUT", hostsBody, saved)
	// 第二个页面使用先前读取的空列表保存. 只有重新加载后才能清空现有记录.
	if got := settingRequest(h, c, hostsPath, "PUT", empty, nil); got.Code != 412 || got.Body.Len() != 0 || r.writes != 1 {
		t.Fatalf("stale page: HTTP %d, writes=%d", got.Code, r.writes)
	}
	check("GET", "", saved)
	check("PUT", hostPayload("[]", revision), empty)
	check("GET", "", empty)
	if r.writes != 2 || r.hosts == nil || len(r.hosts) != 0 {
		t.Fatal("expected two writes and explicit empty list")
	}
}

func TestHostsValidation(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	invalid := []string{
		`{"hosts":[]}`, `{"hosts":[],"revision":null}`, `{"hosts":[],"revision":1}`,
		hostPayload("[]", ""), hostPayload("[]", strings.Repeat("g", 32)), hostPayload("[]", emptyHostsRevision+"0"),
		fmt.Sprintf(`{"hosts":[],"revision":%q,"revision":%q}`, emptyHostsRevision, emptyHostsRevision),
		hostsBody + "{}", hostsBody + strings.Repeat(" ", 96<<10),
	}
	for _, body := range []string{
		"null", "{}", "[]", `{"Hosts":[]}`, `{"hosts":null}`, `{"hosts":"[]"}`, `{"hosts":{}}`,
		`{"hosts":[],"hosts":[]}`, `{"hosts":[],"extra":true}`, `{"hosts":[null]}`, `{"hosts":[{}]}`,
		`{"hosts":[{"name":"router"}]}`, `{"hosts":[{"ip":"::"}]}`, `{"hosts":[{"Name":"router","ip":"::"}]}`,
		`{"hosts":[{"name":"router","ip":"::","other":true}]}`, `{"hosts":[{"ip":"::","ip":"::","name":"router"}]}`,
		`{"hosts":[{"name":"router","name":"router","ip":"::"}]}`, `{"hosts":[{"name":"x","ip":null}]}`,
		`{"hosts":[{"name":"*.local","ip":"::"}]}`, `{"hosts":[{"name":"x","ip":"::/0"}]}`,
		`{"hosts":[{"name":"x","ip":"::"},{"name":"X.","ip":"::1"}]}`,
	} {
		invalid = append(invalid, strings.Replace(body, "{", `{"revision":"`+emptyHostsRevision+`",`, 1))
	}
	for _, body := range invalid {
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
		body := hostPayload("["+strings.Join(rows[:size], ",")+"]", emptyHostsRevision)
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
		{"PUT", &r.writeErr, fmt.Errorf("wrapped: %w", openwrt.ErrHostsChanged), 412},
		{"PUT", &r.writeErr, fmt.Errorf("wrapped: %w", openwrt.ErrHostsPending), 423},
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
