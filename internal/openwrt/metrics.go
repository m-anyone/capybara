package openwrt

import (
	"encoding/json"
	"net/netip"
)

type Interface struct {
	Up       bool   `json:"up"`
	Address  string `json:"address"`
	Protocol string `json:"protocol"`
	Device   string `json:"device"`
	Uptime   uint64 `json:"uptime"`
}

// 独立解析可选字段, 某个值缺失或格式异常时仍展示其他有效指标.
func optional[T any](raw json.RawMessage) T {
	var value T
	if len(raw) != 0 && json.Unmarshal(raw, &value) != nil {
		var zero T
		return zero
	}
	return value
}

func loadAverage(raw json.RawMessage) []float64 {
	// Linux sysinfo 按 1, 5, 15 分钟的顺序返回带 16 位小数的定点负载.
	load := optional[[]uint32](raw)
	if len(load) != 3 {
		return nil
	}
	values := make([]float64, 3)
	for i, value := range load {
		values[i] = float64(value) / 65536.0
	}
	return values
}

func readInterface(raw json.RawMessage) Interface {
	fields := optional[map[string]json.RawMessage](raw)
	result := Interface{
		Up:       optional[bool](fields["up"]),
		Protocol: optional[string](fields["proto"]),
		Device:   optional[string](fields["l3_device"]),
		Uptime:   optional[uint64](fields["uptime"]),
	}
	if result.Device == "" {
		result.Device = optional[string](fields["device"])
	}
	addresses := optional[[]json.RawMessage](fields["ipv4-address"])
	if len(addresses) > 0 {
		var first struct {
			Address string `json:"address"`
		}
		if json.Unmarshal(addresses[0], &first) == nil {
			if ip, err := netip.ParseAddr(first.Address); err == nil && ip.Is4() {
				result.Address = ip.String()
			}
		}
	}
	return result
}
