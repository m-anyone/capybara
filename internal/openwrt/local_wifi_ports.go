package openwrt

import (
	"context"
	"net"
	"strconv"
)

// 管理页开关只放行 LuCI 的标准端口和卡皮巴拉实际配置的 TCP 端口.
// 从本地启动参数取值, 避免根据浏览器传入的 Host 生成防火墙规则.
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
	// 和独立 WiFi, 限速规则共用 firewall 写锁. 后续创建的网段沿用生效端口.
	select {
	case wifiWrites <- struct{}{}:
		defer func() { <-wifiWrites }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	previous := c.managementPorts
	c.managementPorts = managementPorts(port)
	if err := c.ensureManagementAccess(ctx, root); err != nil {
		c.managementPorts = previous
		return err
	}
	return nil
}
