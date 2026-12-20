package openwrt

import (
	"context"
	"fmt"
	"sync"
	"time"
)

type WiFiHealthTarget struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

func (t WiFiHealthTarget) Valid() bool {
	return len(t.ID) <= 128 && wifiSection.MatchString(t.ID) && ValidRevision(t.Revision)
}

type WiFiHealth struct {
	Checks []WiFiHealthCheck `json:"checks"`
}

type WiFiHealthCheck struct {
	Key    string `json:"key"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Radio  string `json:"radio,omitempty"`
}

func healthCheck(key, status, detail string) WiFiHealthCheck {
	return WiFiHealthCheck{Key: key, Status: status, Detail: detail}
}

func (c *Client) WiFiHealth(ctx context.Context, target WiFiHealthTarget) (WiFiHealth, error) {
	return c.checkWiFiHealth(ctx, target, wifiHealthDNS, wifiHealthInternet)
}

type wifiHealthProbe func(context.Context, string) WiFiHealthCheck

// 每次仅采样选中热点. 探测期间允许继续编辑, 返回前重新核对热点版本.
func (c *Client) checkWiFiHealth(ctx context.Context, target WiFiHealthTarget, dns, internet wifiHealthProbe) (WiFiHealth, error) {
	if !target.Valid() {
		return WiFiHealth{}, ErrInvalidWiFi
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var sample wifiHealthSample
	if err := c.runWiFiScript(ctx, wifiHealthCode, target, &sample); err != nil {
		return WiFiHealth{}, err
	}
	if sample.Conflict {
		return WiFiHealth{}, ErrWiFiConflict
	}
	ap := sample.AP
	if ap.ID != target.ID || !validWiFiRadios(ap.Radio, ap.Secondary) {
		return WiFiHealth{}, errResponse
	}
	probe, stop := context.WithTimeout(ctx, 300*time.Millisecond)
	ap.setRuntime(probe, sample.Runtime)
	stop()
	var report WiFiHealth
	for _, band := range ap.Runtime {
		report.Checks = append(report.Checks, wifiHealthBand(band))
	}
	if ap.Disabled {
		for _, key := range []string{"bridge", "dhcp", "dns", "firewall", "internet"} {
			report.Checks = append(report.Checks, healthCheck(key, "skip", "启用 WiFi 后可检查此项."))
		}
	} else {
		report.Checks = append(report.Checks, c.wifiHealthNetwork(ctx, sample, dns, internet)...)
	}
	if err := ctx.Err(); err != nil {
		return WiFiHealth{}, err
	}
	var current bool
	if err := c.runWiFiScript(ctx, wifiHealthConfirmCode, target, &current); err != nil {
		return WiFiHealth{}, err
	}
	if !current {
		return WiFiHealth{}, ErrWiFiConflict
	}
	return report, nil
}

func (c *Client) wifiHealthNetwork(ctx context.Context, s wifiHealthSample, dns, internet wifiHealthProbe) []WiFiHealthCheck {
	bridge, gateway := s.checkBridge()
	ap := s.AP
	managed := wifiManagedName.MatchString(s.Name)
	dhcp := healthCheck("dhcp", "unknown", "地址分配由原网络管理, 请核对终端的 IP 地址和租约.")
	firewall := healthCheck("firewall", "unknown", "此热点沿用系统规则, 请在 LuCI 核对所属区域和转发权限.")
	resolve := healthCheck("dns", "skip", "确认热点的 IPv4 网关后可检查域名解析.")
	outbound := healthCheck("internet", "skip", "确认热点的 IPv4 网关后可测试公网连接.")

	// 独立检查共用总时限. 单项服务异常时仍返回其它项目的结果.
	var checks sync.WaitGroup
	if managed {
		if ap.Gateway == "" {
			firewall = healthCheck("firewall", "fail", "独立网段配置缺失, 请核对网络接口和防火墙区域.")
		} else {
			zone := wifiZone{Gateway: ap.Gateway, Internet: ap.Internet, LAN: ap.LAN, Admin: ap.Admin}
			checks.Go(func() { dhcp = c.wifiHealthDHCP(ctx, s.Name, ap.Gateway) })
			checks.Go(func() { firewall = c.wifiHealthFirewall(ctx, s.Name, zone) })
		}
	}
	switch {
	case !ap.Internet:
		resolve = healthCheck("dns", "skip", "公网访问已关闭, 已跳过公网域名解析.")
		outbound = healthCheck("internet", "skip", "此热点已按设置关闭公网访问.")
	case !managed && s.Name != "lan":
		resolve = healthCheck("dns", "skip", "请用连接此网络的设备测试域名解析.")
		outbound = healthCheck("internet", "skip", "公网访问由原网络管理, 请用已连接的设备验证.")
	case gateway != "":
		checks.Go(func() { resolve = dns(ctx, gateway) })
		checks.Go(func() { outbound = internet(ctx, gateway) })
	}
	checks.Wait()
	// 静态 IP 或刚关联的设备也可能缺少租约. 报告可核对的数量, 交由终端确认.
	if dhcp.Status == "pass" && ap.Connected != nil && *ap.Connected > 0 && s.Leases != nil {
		dhcp.Detail += fmt.Sprintf(" 已连接 %d 台, 其中 %d 台有本段租约.", *ap.Connected, *s.Leases)
		if *s.Leases < *ap.Connected {
			dhcp.Status = "unknown"
			dhcp.Detail += " 请核对静态 IP 或续租 DHCP."
		}
	}
	return []WiFiHealthCheck{bridge, dhcp, resolve, firewall, outbound}
}

func wifiHealthBand(band WiFiBandRuntime) WiFiHealthCheck {
	check := healthCheck("radio", "unknown", "暂时无法读取热点状态, 请稍后重新检查.")
	check.Radio = band.Radio
	switch band.State {
	case "disabled":
		check.Status, check.Detail = "skip", "此热点已停用."
	case "running":
		check.Status, check.Detail = "pass", "热点已启动, 正在提供无线接入."
	case "starting":
		check.Detail = "无线网卡正在启动, 请稍后重新检查."
	case "dfs":
		check.Detail = "正在检测雷达信号, 请等待几分钟后重新检查."
	case "failed":
		check.Status = "fail"
		check.Detail = map[string]string{
			"setup_failed": "无线网卡启动失败, 请检查信道和网卡设置.",
			"radio_down":   "无线网卡已关闭, 请核对网卡的启用状态.",
			"ap_missing":   "缺少热点接口, 请在系统日志中查看无线启动记录.",
			"ap_disabled":  "热点服务已停用, 请检查 hostapd 日志.",
		}[band.Reason]
	default:
		if band.Reason == "config_changed" {
			check.Detail = "运行中的热点与当前配置不一致, 请等待无线重载后重新检查."
		}
	}
	return check
}
