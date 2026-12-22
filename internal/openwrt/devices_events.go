package openwrt

type DeviceEventKind uint8

const (
	DeviceEventsReady DeviceEventKind = iota + 1
	DeviceRefresh
	DeviceWiFiJoin
	DeviceWiFiLeave
	DeviceBridgeJoin
	DeviceBridgeLeave
	DeviceReachable
	DeviceUnreachable
)

// DeviceEvent 由路由器本机发出. hostapd 确认接入的时间可用于历史, 网络表变化用于触发核对.
type DeviceEvent struct {
	Kind                                DeviceEventKind
	MAC, Interface, SSID, Band, Address string
}
