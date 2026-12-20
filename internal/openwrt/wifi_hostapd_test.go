package openwrt

import (
	"context"
	"crypto/rand"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestHostapdState(t *testing.T) {
	const bss = "bss[0]=phy1-ap0\nssid[0]=Other\nbss[12]=phy1-ap1\nbssid[12]=aa:bb:cc:dd:ee:ff\nssid[12]=Home\n"
	for _, state := range []string{"DFS", "ENABLED", "DISABLED", "ACS", "COUNTRY_UPDATE", "HT_SCAN", "UNINITIALIZED"} {
		reply := "state=" + state + "\nfreq=5500\n" + bss
		if got := parseHostapdState(reply, "phy1-ap1", "Home"); got != state {
			t.Errorf("state %q, got %q", state, got)
		}
	}

	const enabled = "state=ENABLED\n" + bss
	for _, tc := range []struct{ name, reply string }{
		{"other interface", "state=ENABLED\nbss[0]=phy1-ap0\nssid[0]=Home\n"},
		{"other SSID", "state=ENABLED\nbss[0]=phy1-ap1\nssid[0]=Other\nssid[1]=Home\n"},
		{"duplicate interface", enabled + "bss[2]=phy1-ap1\nssid[2]=Home\n"},
		{"duplicate index", enabled + "bss[12]=phy1-ap0\n"},
		{"duplicate SSID field", enabled + "ssid[12]=Other\n"},
		{"duplicate state", enabled + "state=DFS\n"},
		{"missing state", bss},
		{"unknown state", "state=unexpected\n" + bss},
		{"bad index", "state=DFS\nbss[x]=phy1-ap1\nssid[x]=Home\n"},
		{"truncated", strings.TrimSuffix(enabled, "\n")},
		{"failed", "FAIL\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseHostapdState(tc.reply, "phy1-ap1", "Home"); got != "" {
				t.Errorf("unexpected state %q", got)
			}
		})
	}
}

func TestHostapdEscapedSSID(t *testing.T) {
	const prefix = "state=DFS\nbss[0]=ap0\nssid[0]="
	for _, tc := range []struct{ ssid, encoded, want string }{
		{" 家=\"\\ ", " \\xe5\\xae\\xb6=\\\"\\\\ ", "DFS"},
		{"\\xe5\\xae\\xb6", "\\\\xe5\\\\xae\\\\xb6", "DFS"},
		{"\\xe5\\xae\\xb6", "\\xe5\\xae\\xb6", ""},
		{"家", "\\\\xe5\\\\xae\\\\xb6", ""},
		{" Home ", "Home", ""},
	} {
		if got := parseHostapdState(prefix+tc.encoded+"\n", "ap0", tc.ssid); got != tc.want {
			t.Errorf("SSID %q, got %q, want %q", tc.ssid, got, tc.want)
		}
	}
}

func TestHostapdInterface(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../ap0", "ap/0", "ap0\n", "ap\x00", strings.Repeat("a", 16)} {
		if hostapdInterface.MatchString(name) {
			t.Errorf("accepted interface %q", name)
		}
	}
	if !hostapdInterface.MatchString("phy1-ap0.10") {
		t.Error("rejected valid interface")
	}
}

func TestHostapdControlSocket(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux abstract unixgram sockets")
	}
	const reply = "state=DFS\nbss[0]=phy1-ap0\nssid[0]=Home\n"
	for _, tc := range []struct{ name, reply, want string }{
		{"status", reply, "DFS"},
		{"oversized", reply + strings.Repeat("\n", hostapdReplyLimit), ""},
		{"timeout", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 两端均使用唯一的抽象地址, 与路由器的真实控制口隔离.
			dir := "@capybara-test-" + rand.Text()
			server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Net: "unixgram", Name: dir + "/phy1-ap0"})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			if err := server.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			result := make(chan string, 1)
			go func() { result <- readHostapdState(ctx, dir, "phy1-ap0", "Home") }()
			var buf [32]byte
			n, peer, err := server.ReadFromUnix(buf[:])
			if err != nil {
				t.Fatal(err)
			}
			if string(buf[:n]) != "STATUS" || peer == nil || !strings.HasPrefix(peer.Name, "@") {
				t.Fatalf("unexpected request %q from %v", buf[:n], peer)
			}
			if tc.reply != "" {
				if _, err := server.WriteToUnix([]byte(tc.reply), peer); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case got := <-result:
				if got != tc.want {
					t.Errorf("got %q, want %q", got, tc.want)
				}
			case <-ctx.Done():
				t.Fatal("STATUS timed out at the caller's deadline")
			}
		})
	}
}
