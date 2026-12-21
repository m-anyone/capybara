package openwrt

import (
	"context"
	"sync"
)

// 复用 WiFi 列表的热点分组, 双频热点计一次, 已停用的热点也计入总数.
const statusWiFiCountCode = wifiCursor + `printf("%J", length(networks));`

// 在线判断只需要关联设备的 MAC 和接口. 省去热点详情, 主机名和租约查询.
const statusDevicesCode = deviceLinksCode + `let stationDetails = false;` + deviceAssociationsCode + deviceNeighborsCode + `
printf("%J", {lan, wan, ports, stations, neighbors});
`

// 两项并行读取, 各自用 nil 标记暂不可用, 保留成功读到的零值.
func (c *Client) statusCounts(ctx context.Context) (wifiCount, deviceCount *int) {
	var reads sync.WaitGroup
	reads.Go(func() {
		var count *int
		if err := c.runUCIScript(ctx, statusWiFiCountCode, nil, &count); err == nil && count != nil && *count >= 0 {
			wifiCount = count
		}
	})
	if devices, err := c.readDevices(ctx, statusDevicesCode); err == nil {
		count := len(devices)
		deviceCount = &count
	}
	reads.Wait()
	return
}
