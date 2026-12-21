package openwrt

import (
	"context"
	"net"
	"strconv"
)

// 全局 HTTP 入口来自 LuCI 标准端口和卡皮巴拉实际监听地址.
// SSH 端口由接口脚本从 Dropbear 配置读取, 仅用于受管的独立 WiFi.
func NewForListener(address string) *Client {
	client := New()
	_, raw, _ := net.SplitHostPort(address)
	port, _ := strconv.Atoi(raw)
	client.managementPorts = managementPorts(port)
	return client
}

func managementPorts(port int) string {
	if port <= 0 || port > 65535 || port == 80 || port == 443 {
		return "80 443"
	}
	return "80 443 " + strconv.Itoa(port)
}

func (c *Client) SetManagementPort(ctx context.Context, port int) error {
	return c.setManagementPort(ctx, port, "")
}

func (c *Client) setManagementPort(ctx context.Context, port int, root string) error {
	if port <= 0 || port > 65535 {
		return ErrManagementAccess
	}
	return WithFirewallWrite(ctx, func() error {
		previous := c.managementPorts
		c.managementPorts = managementPorts(port)
		if err := c.ensureManagementAccess(ctx, root); err != nil {
			c.managementPorts = previous
			return err
		}
		return nil
	})
}

// WithFirewallWrite 串行化 WiFi, 限速, 管理端口及独立服务对 firewall 的写入.
func WithFirewallWrite(ctx context.Context, write func() error) error {
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return write()
}
