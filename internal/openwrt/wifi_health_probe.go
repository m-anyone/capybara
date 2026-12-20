package openwrt

import (
	"context"
	"net"
	"sync/atomic"
	"time"
)

// 使用热点地址上的 DNS 服务, 查询固定域名. 系统 hosts 命中时单独标明检查范围.
func wifiHealthDNS(ctx context.Context, gateway string) WiFiHealthCheck {
	return checkWiFiDNS(ctx, gateway, (&net.Dialer{}).DialContext)
}

type wifiDial func(context.Context, string, string) (net.Conn, error)

func checkWiFiDNS(ctx context.Context, gateway string, dial wifiDial) WiFiHealthCheck {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var queried atomic.Bool
	resolver := net.Resolver{PreferGo: true, Dial: func(_ context.Context, network, _ string) (net.Conn, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		queried.Store(true)
		conn, err := dial(ctx, network, net.JoinHostPort(gateway, "53"))
		if err == nil {
			// 解析器有独立的重试时限. 弹窗关闭或检查超时时立即结束在途查询.
			context.AfterFunc(ctx, func() { conn.Close() })
		}
		return conn, err
	}}
	addrs, err := resolver.LookupIP(ctx, "ip4", "www.apple.com.")
	switch {
	case !queried.Load():
		return healthCheck("dns", "unknown", "本机解析结果来自其它来源, 请在终端核对 DNS 服务器.")
	case err != nil || len(addrs) == 0:
		return healthCheck("dns", "fail", gateway+" 解析 www.apple.com 失败, 请检查 DNS 监听接口和上游服务器.")
	}
	for _, addr := range addrs {
		if !addr.IsGlobalUnicast() || addr.IsPrivate() {
			return healthCheck("dns", "unknown", "www.apple.com 指向本地或保留地址, 请核对自定义 host 和 DNS 过滤规则.")
		}
	}
	return healthCheck("dns", "pass", gateway+" 已返回 www.apple.com 的 IPv4 地址.")
}

// 绑定网关地址以覆盖按来源选路的场景. 此探测走本机输出路径, 终端转发由防火墙检查单独核对.
func wifiHealthInternet(ctx context.Context, gateway string) WiFiHealthCheck {
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(gateway)}, Timeout: 1500 * time.Millisecond}
	return checkWiFiInternet(ctx, gateway, dialer.DialContext)
}

func checkWiFiInternet(ctx context.Context, gateway string, dial wifiDial) WiFiHealthCheck {
	for _, address := range []string{"1.1.1.1:443", "223.5.5.5:443"} {
		if ctx.Err() != nil {
			break
		}
		conn, err := dial(ctx, "tcp4", address)
		if err == nil {
			conn.Close()
			return healthCheck("internet", "pass", "路由器已从 "+gateway+" 连接到 "+address+".")
		}
	}
	return healthCheck("internet", "fail", "路由器从 "+gateway+" 连接两个公网测试地址均失败, 请检查 WAN 连接和策略路由.")
}
