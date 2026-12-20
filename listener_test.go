package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func localListener(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func testPort(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }

func TestChangeListener(t *testing.T) {
	old, probe := localListener(t), localListener(t)
	before, after := testPort(old), testPort(probe)
	firewall := before
	fail := false
	var svc *service
	svc = newService(func(ctx context.Context, port int) error {
		if svc.port() != 0 {
			t.Error("serving during firewall reload")
		}
		firewall = port
		if port == after && fail {
			return errors.New("reload failed")
		}
		return nil
	})
	svc.listen = func(port int) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port)) }
	svc.http.Handler = svc.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	svc.start(old)
	t.Cleanup(func() { svc.http.Close() })

	transport := &http.Transport{MaxIdleConnsPerHost: 1}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: time.Second}
	get := func(port, want int) {
		t.Helper()
		url := "http://127.0.0.1:" + strconv.Itoa(port)
		response, err := client.Get(url)
		if err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("%s: got %d, want %d", url, response.StatusCode, want)
		}
	}
	get(before, 204)
	var saveErr error
	saves := 0
	commit := func(ctx context.Context) error {
		saves++
		if firewall != after {
			t.Error("saved before firewall update")
		}
		return saveErr
	}
	change := func() error { return svc.changePort(t.Context(), after, commit) }
	if err := change(); !errors.Is(err, syscall.EADDRINUSE) || saves != 0 || firewall != before {
		t.Fatalf("busy port: %v", err)
	}
	probe.Close()
	fail = true
	if change() == nil || saves != 0 || firewall != before || svc.port() != before {
		t.Fatal("failed to restore firewall")
	}
	get(before, 204)
	fail = false
	saveErr = fmt.Errorf("db locked")
	if err := change(); !errors.Is(err, saveErr) || saves != 1 || firewall != before || svc.port() != before {
		t.Fatalf("failed to restore previous port: %v", err)
	}
	get(before, 204)
	saveErr = nil
	if err := change(); err != nil || saves != 2 || firewall != after || svc.port() != after {
		t.Fatalf("switch failed: %v", err)
	}
	// 旧的 HTTP 长连接仍然存在, 同一连接上的后续请求应被拒绝.
	get(before, 503)
	get(after, 204)
	if conn, err := net.DialTimeout("tcp", old.Addr().String(), time.Second); err == nil {
		conn.Close()
		t.Fatal("old port still accepts connections")
	}
}
