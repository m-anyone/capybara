package openwrt

// WiFiLimit 按独立网桥汇总所有频段的流量. 单位为 Kbps, 0 表示该方向不限速.
type WiFiLimit struct {
	Upload   int `json:"upload"`
	Download int `json:"download"`
}

func ValidWiFiLimit(limit WiFiLimit) bool {
	const maximum = 10_000_000
	return limit.Upload >= 0 && limit.Upload <= maximum && limit.Download >= 0 && limit.Download <= maximum
}

// 过渡策略逐方向选择更严格的上限, 在无线配置核验后再放宽.
func restrictedRate(old, next int) int {
	if old == 0 {
		return next
	}
	if next == 0 {
		return old
	}
	return min(old, next)
}
