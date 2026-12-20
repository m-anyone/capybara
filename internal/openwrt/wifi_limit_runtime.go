package openwrt

import (
	"context"
	"strconv"
	"strings"
)

// 从内核回读实际挂载点和速率. 同一网桥每个方向只有一个令牌桶, 其它热点独立校验.
func wifiLimitActive(table, name string, want WiFiLimit) bool {
	if !wifiManagedName.MatchString(name) || !strings.Contains(table, "chain cb_access_v1 ") {
		return false
	}
	return wifiRateActive(table, name, "upload", "prerouting", "iifname", want.Upload) &&
		wifiRateActive(table, name, "download", "postrouting", "oifname", want.Download)
}

func wifiRateActive(table, name, direction, hook, iface string, kbps int) bool {
	marker := "cb-limit-" + direction + "-" + name + "-"
	_, tail, ok := strings.Cut(table, "chain wifi_"+direction+" {")
	chain, _, closed := strings.Cut(tail, "}")
	bridge := `"br-` + name + `"`
	// 同时核对网桥和标记, 识别重复规则及取消限速后残留的无标记规则.
	if kbps == 0 {
		return !strings.Contains(table, marker) && (!ok || closed && !strings.Contains(chain, bridge))
	}
	if !ok || !closed || !strings.Contains(chain, "type filter hook "+hook+" priority ") ||
		strings.Count(table, marker) != 1 || strings.Count(chain, bridge) != 1 {
		return false
	}
	for line := range strings.Lines(chain) {
		if !strings.Contains(line, `drop comment "`+marker+strconv.Itoa(kbps)+`"`) {
			continue
		}
		prefix := iface + " " + bridge + " limit rate over "
		text, found := strings.CutPrefix(strings.TrimSpace(line), prefix)
		fields := strings.Fields(text)
		if !found || len(fields) < 2 || !strings.Contains(text, " counter ") {
			return false
		}
		// nft 会将恰好整除的字节速率显示成 kbytes 或 mbytes.
		rate, err := strconv.ParseInt(fields[0], 10, 64)
		unit := map[string]int64{"bytes/second": 1, "kbytes/second": 1024, "mbytes/second": 1024 * 1024}[fields[1]]
		return err == nil && rate > 0 && rate <= 1_250_000_000 && rate*unit == int64(kbps)*125
	}
	return false
}

func (c *Client) checkWiFiLimit(ctx context.Context, name string, before, after *wifiZone) error {
	var limit WiFiLimit
	if after != nil {
		limit = after.Limit
	}
	// 启动时恢复先于系统脚本安装, 旧版没有限速的操作仍可按原流程恢复.
	if !c.accessReady && limit == (WiFiLimit{}) && (before == nil || before.Limit == (WiFiLimit{})) {
		return nil
	}
	table, err := c.localCommand(ctx, "/usr/sbin/nft", "-n", "list", "table", "inet", "capybara_wire")
	if err != nil || !wifiLimitActive(table, name, limit) {
		return errUnavailable
	}
	return nil
}
