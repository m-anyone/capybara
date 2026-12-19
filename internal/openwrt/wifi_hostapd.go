package openwrt

import (
	"context"
	"crypto/rand"
	"net"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const hostapdReplyLimit = 8192

var (
	hostapdInterface = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$")
	hostapdBSSKey    = regexp.MustCompile("^bss\\[(0|[1-9][0-9]*)\\]$")
)

// 首次 DFS 检测期间, hostapd 可能已开放控制口, 稍后才注册对应的 ubus 对象.
func hostapdState(ctx context.Context, ifname, ssid string) string {
	return readHostapdState(ctx, "/var/run/hostapd", ifname, ssid)
}

func readHostapdState(ctx context.Context, dir, ifname, ssid string) string {
	if runtime.GOOS != "linux" || ctx.Err() != nil || !hostapdInterface.MatchString(ifname) || !validSSID(ssid) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()

	// Linux 抽象地址随连接释放. 连接到指定的本机控制口, 只接收该端点的回复.
	dialer := net.Dialer{LocalAddr: &net.UnixAddr{Net: "unixgram", Name: "@capybara-" + rand.Text()}}
	conn, err := dialer.DialContext(ctx, "unixgram", dir+"/"+ifname)
	if err != nil {
		return ""
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return ""
	}
	const command = "STATUS"
	if n, err := conn.Write([]byte(command)); err != nil || n != len(command) {
		return ""
	}

	// 多读一个字节识别被截断的超长数据报.
	var buf [hostapdReplyLimit + 1]byte
	n, err := conn.Read(buf[:])
	if err != nil || n > hostapdReplyLimit || ctx.Err() != nil {
		return ""
	}
	return parseHostapdState(string(buf[:n]), ifname, ssid)
}

func parseHostapdState(reply, ifname, ssid string) string {
	if !strings.HasSuffix(reply, "\n") {
		return ""
	}
	// STATUS 的 state 属于整张网卡. 接口名和 SSID 必须指向同一条 BSS 记录.
	fields := make(map[string]string)
	var ssidKey string
	for line := range strings.SplitSeq(reply, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || (key != "state" && !strings.HasPrefix(key, "bss[") && !strings.HasPrefix(key, "ssid[")) {
			continue
		}
		if _, duplicate := fields[key]; duplicate {
			return ""
		}
		fields[key] = value
		if value == ifname && hostapdBSSKey.MatchString(key) {
			if ssidKey != "" {
				return ""
			}
			ssidKey = "ssid" + key[len("bss"):]
		}
	}
	if ssidKey == "" || fields[ssidKey] != hostapdSSID(ssid) {
		return ""
	}
	switch state := fields["state"]; state {
	case "UNINITIALIZED", "DISABLED", "COUNTRY_UPDATE", "ACS", "HT_SCAN", "DFS", "ENABLED":
		return state
	}
	return ""
}

// hostapd 的 wpa_ssid_txt 按字节转义已校验的 SSID, 原样比较可区分字面反斜杠与十六进制转义.
func hostapdSSID(ssid string) string {
	const hex = "0123456789abcdef"
	var encoded strings.Builder
	for i := 0; i < len(ssid); i++ {
		b := ssid[i]
		switch {
		case b == '"' || b == '\\':
			encoded.WriteByte('\\')
			encoded.WriteByte(b)
		case b >= 127:
			encoded.WriteString("\\x")
			encoded.WriteByte(hex[b>>4])
			encoded.WriteByte(hex[b&15])
		default:
			encoded.WriteByte(b)
		}
	}
	return encoded.String()
}
