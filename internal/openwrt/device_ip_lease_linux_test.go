package openwrt

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// 通过独立网络命名空间模拟每次开机, ip 和 dnsmasq 只使用该空间的回环接口.
// 子进程直接加载 OpenWrt 生成的配置, 在卡皮巴拉停运时完成分配.
func TestDeviceIPLease(t *testing.T) {
	if os.Getenv("CAPYBARA_TEST_IP_LEASE") == "1" {
		checkLocalLease(t, os.Getenv("CAPYBARA_TEST_IP"))
		return
	}
	c, dir := isolatedDeviceIP(t, "config dnsmasq 'main'\n option domain 'lan'\n")
	check := nativeDeviceHost(t, dir)
	ctx := t.Context()
	state, err := c.DeviceIP(ctx, laptopMAC)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"192.168.1.29", "192.168.1.32", ""} {
		state, err = c.SetDeviceIP(ctx, laptopMAC, state.Revision, target)
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if target != "" {
			want = "dhcp-host=" + laptopMAC + "," + target
		}
		check(want)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run", "^TestDeviceIPLease$")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CAPYBARA_TEST_IP_LEASE=1", "CAPYBARA_TEST_IP="+target)
		out, err := cmd.CombinedOutput()
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EINVAL) {
			t.Skip("requires network namespaces")
		}
		if err != nil {
			t.Fatal(err, string(out))
		}
	}
}

func checkLocalLease(t *testing.T, target string) {
	if links, err := net.Interfaces(); err != nil || len(links) != 1 || links[0].Name != "lo" {
		t.Fatal("expected isolated loopback")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	for _, args := range [][]string{{"link", "set", "lo", "up"}, {"addr", "add", "192.168.1.1/24", "dev", "lo"}} {
		if out, err := exec.CommandContext(ctx, "ip", args...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	service := exec.CommandContext(ctx, "/usr/sbin/dnsmasq", "-d", "--user=root", "--port=0", "--no-hosts", "--no-ping",
		"--no-resolv", "--interface=lo", "--dhcp-authoritative", "--dhcp-range=192.168.1.100,192.168.1.149,255.255.255.0,2h",
		"--dhcp-leasefile="+dir+"/leases", "--pid-file="+dir+"/pid", "--conf-file="+dir+"/dnsmasq.conf", "--log-facility=-")
	service.Stdout, service.Stderr = os.Stdout, os.Stderr
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Process.Signal(syscall.SIGTERM); _ = service.Wait() }()
	client, err := net.ListenUDP("udp4", &net.UDPAddr{Port: 68})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// DHCPDISCOVER 和 DHCPREQUEST 使用同一交易编号, MAC 和广播应答标志.
	packet := make([]byte, 240)
	packet[0], packet[1], packet[2], packet[7], packet[10] = 1, 1, 6, 42, 128
	mac, _ := net.ParseMAC(laptopMAC)
	copy(packet[28:34], mac)
	copy(packet[236:], []byte{99, 130, 83, 99})
	var offered net.IP
	for _, kind := range []byte{1, 3} {
		payload := append(packet, 53, 1, kind)
		if offered != nil {
			payload = append(payload, 50, 4)
			payload = append(payload, offered...)
			payload = append(payload, 54, 4, 192, 168, 1, 1)
		}
		payload = append(payload, 255)
		payload = append(payload, make([]byte, 300-len(payload))...)
		reply := localDHCPReply(t, ctx, client, payload)
		ip := net.IP(reply[16:20])
		if (target != "" && ip.String() != target) || (target == "" && (ip[3] < 100 || ip[3] > 149)) {
			t.Fatalf("expected %q or its dynamic pool, got %v", target, ip)
		}
		if offered != nil && !ip.Equal(offered) {
			t.Fatal(ip, offered)
		}
		offered = ip
	}
}

func localDHCPReply(t *testing.T, ctx context.Context, client *net.UDPConn, payload []byte) []byte {
	t.Helper()
	server := &net.UDPAddr{IP: net.IPv4(192, 168, 1, 1), Port: 67}
	for ctx.Err() == nil {
		if _, err := client.WriteToUDP(payload, server); err != nil {
			t.Fatal(err)
		}
		// 独立实例刚启动时可能尚未绑定端口. 在总时限内重试.
		client.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		reply := make([]byte, 1500)
		n, _, err := client.ReadFromUDP(reply)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if err != nil || n < 243 || reply[0] != 2 || reply[7] != 42 || reply[240] != 53 || reply[242] != map[byte]byte{1: 2, 3: 5}[payload[242]] {
			t.Fatal("unexpected DHCP reply", n, err, reply[242])
		}
		return reply[:n]
	}
	t.Fatal(ctx.Err())
	return nil
}
