package openwrt

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// 内存连接只答复本次 A 查询. 按 DNS 流格式保留原问题和事务号, 略去 EDNS 附加记录.
func healthDNSReply(conn net.Conn, ip net.IP) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return
	}
	packet := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(conn, packet); err != nil || len(packet) < 17 {
		return
	}
	name := "\x03www\x05apple\x03com\x00"
	if !strings.HasPrefix(string(packet[12:]), name+"\x00\x01\x00\x01") {
		return
	}
	response := append(packet[:12+len(name)+4], 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4)
	response = append(response, ip.To4()...)
	response[2], response[3], response[7], response[11] = 0x81, 0x80, 1, 0
	binary.BigEndian.PutUint16(size[:], uint16(len(response)))
	conn.Write(append(size[:], response...))
}

func TestWiFiHealthDNS(t *testing.T) {
	for _, tc := range []struct{ address, want string }{
		{"93.184.216.34", "pass"}, {"192.168.1.50", "unknown"}, {"0.0.0.0", "unknown"}, {"127.0.0.1", "unknown"}, {"", "fail"},
	} {
		dial := func(_ context.Context, network, address string) (net.Conn, error) {
			if network != "udp" || address != "192.168.240.1:53" {
				t.Errorf("unexpected probe %s %s", network, address)
			}
			if tc.address == "" {
				return nil, errors.New("private detail")
			}
			client, server := net.Pipe()
			go healthDNSReply(server, net.ParseIP(tc.address))
			return client, nil
		}
		result := checkWiFiDNS(t.Context(), healthDHCPIP, dial)
		if result.Key != "dns" || result.Status != tc.want || strings.Contains(result.Detail, "private detail") {
			t.Fatalf("answer %s: %+v", tc.address, result)
		}
	}
}

func TestWiFiHealthInternet(t *testing.T) {
	for _, succeed := range []int{1, 2, 0} {
		attempt := 0
		dial := func(_ context.Context, network, address string) (net.Conn, error) {
			attempt++
			if network != "tcp4" || attempt > 2 || address != []string{"1.1.1.1:443", "223.5.5.5:443"}[attempt-1] {
				t.Fatalf("unexpected TCP probe %s %s", network, address)
			}
			if attempt != succeed {
				return nil, errors.New("private detail")
			}
			client, server := net.Pipe()
			server.Close()
			return client, nil
		}
		result := checkWiFiInternet(t.Context(), healthDHCPIP, dial)
		if result.Key != "internet" || succeed == 0 && (result.Status != "fail" || attempt != 2) ||
			succeed > 0 && (result.Status != "pass" || attempt != succeed) || strings.Contains(result.Detail, "private detail") {
			t.Fatal(succeed, attempt, result)
		}
	}
}

func TestWiFiHealthCancelDNS(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client, peer := net.Pipe()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(time.Second))
	done := make(chan struct{})
	go func() {
		defer close(done)
		checkWiFiDNS(ctx, healthDHCPIP, func(context.Context, string, string) (net.Conn, error) {
			return client, nil
		})
	}()
	var data [2048]byte
	if _, err := peer.Read(data[:]); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := peer.Read(data[:]); err != io.EOF {
		t.Fatalf("DNS connection after cancellation: %v", err)
	}
	<-done
}
