package openwrt

import (
	"net"
	"strconv"
)

// 管理页开关只放行 LuCI 的标准端口和卡皮巴拉实际配置的 TCP 端口.
// 从本地启动参数取值, 避免根据浏览器传入的 Host 生成防火墙规则.
func NewForListener(address string) *Client {
	client := New()
	client.managementPorts = "80 443"
	_, port, err := net.SplitHostPort(address)
	if err == nil {
		n, err := strconv.ParseUint(port, 10, 16)
		if err == nil && n > 0 && n != 80 && n != 443 {
			client.managementPorts += " " + strconv.FormatUint(n, 10)
		}
	}
	return client
}
