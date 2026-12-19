package openwrt

import "context"

// 每次请求从 netifd 和 hostapd 采样. Up 使用指针区分查询失败和明确的网卡关闭.
type wifiBandSample struct {
	Up          *bool  `json:"up"`
	Pending     bool   `json:"pending"`
	SetupFailed bool   `json:"setupFailed"`
	Mismatch    bool   `json:"mismatch"`
	Missing     bool   `json:"missing"`
	CAC         bool   `json:"cac"`
	Status      string `json:"status"`
	Ifname      string `json:"ifname"`
}

// netifd 在重试用尽后的清理阶段也会报告 pending. DFS 仅依据正在进行的检测判断.
// 无客户端和查询不到 hostapd 的情况都不能据此推断热点已经启动或失败.
func (s wifiBandSample) classify() (state, reason string) {
	switch {
	case s.SetupFailed:
		return "failed", "setup_failed"
	case !s.Mismatch && (s.CAC || s.Status == "DFS"):
		return "dfs", ""
	case s.Pending:
		return "starting", ""
	case s.Mismatch:
		return "unknown", "config_changed"
	case s.Up != nil && !*s.Up:
		return "failed", "radio_down"
	case s.Up != nil && s.Missing:
		return "failed", "ap_missing"
	}
	switch s.Status {
	case "ENABLED":
		return "running", ""
	case "DISABLED":
		return "failed", "ap_disabled"
	case "UNINITIALIZED", "COUNTRY_UPDATE", "ACS", "HT_SCAN":
		return "starting", ""
	default:
		return "unknown", "unavailable"
	}
}

func (n *WiFiNetwork) setRuntime(ctx context.Context, samples map[string]wifiBandSample) {
	n.Runtime = nil
	for _, id := range []string{n.Radio, n.Secondary} {
		if id == "" {
			continue
		}
		band := WiFiBandRuntime{Radio: id, State: "disabled"}
		if !n.Disabled {
			sample := samples[id]
			if sample.Ifname != "" && sample.Status == "" && !sample.Mismatch && !sample.SetupFailed && !sample.CAC {
				sample.Status = hostapdState(ctx, sample.Ifname, n.SSID)
			}
			band.State, band.Reason = sample.classify()
		}
		n.Runtime = append(n.Runtime, band)
	}
}
