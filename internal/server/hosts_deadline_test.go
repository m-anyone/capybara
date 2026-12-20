package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

func TestHostsWriteDeadline(t *testing.T) {
	h := newHandler(t, &fakeRouter{})
	cookie := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	for _, tc := range []struct {
		method, body string
		session      *http.Cookie
		status       int
		extend       bool
	}{
		{"GET", "", cookie, 200, false},
		{"PUT", hostsBody, nil, 401, false},
		{"PUT", hostPayload(`[{"name":"nas.lan","ip":"bad"}]`, emptyHostsRevision), cookie, 400, false},
		{"PUT", hostsBody, cookie, 200, true},
	} {
		var writer planDeadlineWriter
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writer.ResponseWriter = w
			h.ServeHTTP(&writer, r)
		})
		earliest := time.Now().Add(30 * time.Second)
		res := settingRequest(handler, tc.session, hostsPath, tc.method, tc.body, nil)
		latest := time.Now().Add(30 * time.Second)
		if res.Code != tc.status {
			t.Fatalf("%s: status=%d, want %d", tc.method, res.Code, tc.status)
		}
		if tc.extend {
			if writer.deadline.Before(earliest) || writer.deadline.After(latest) {
				t.Fatalf("deadline=%v, want [%v, %v]", writer.deadline, earliest, latest)
			}
		} else if !writer.deadline.IsZero() {
			t.Fatalf("%s: unexpected deadline %v", tc.method, writer.deadline)
		}
	}
}

type hostsChangedAfterSave struct{ *fakeRouter }

func (r hostsChangedAfterSave) SetHosts(ctx context.Context, revision string, records []openwrt.Host) error {
	if err := r.fakeRouter.SetHosts(ctx, revision, records); err != nil {
		return err
	}
	// 模拟其他操作在写锁释放后, HTTP 回读前添加了一条记录.
	r.hosts = append(r.hosts, openwrt.Host{Name: "printer.lan", IP: "192.168.1.20"})
	return nil
}

func TestHostsConflictAfterSave(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r).(*api)
	h.router = hostsChangedAfterSave{r}
	cookie := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	got := settingRequest(h, cookie, hostsPath, "PUT", hostsBody, nil)
	if got.Code != 412 || got.Body.Len() != 0 || r.writes != 1 || len(r.hosts) != 3 {
		t.Fatalf("HTTP %d, writes=%d, hosts=%v", got.Code, r.writes, r.hosts)
	}
}
