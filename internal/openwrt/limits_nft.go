package openwrt

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const limitTable = "netdev capybara_limits"
const limitMarker = "cb_limits_v1_"

type limitRules struct {
	script string
	marker string
	hooks  []string
	count  int
}

func makeLimitRules(rows []DeviceLimit, devices []string) (limitRules, error) {
	rules := limitRules{script: "destroy table " + limitTable + "\n"}
	if len(rows) == 0 {
		return rules, nil
	}
	if !validLimits(rows) {
		return limitRules{}, ErrInvalidLimit
	}
	if len(devices) == 0 {
		return limitRules{}, ErrLimitUnavailable
	}
	for _, dev := range devices {
		if !limitInterface.MatchString(dev) {
			return limitRules{}, ErrLimitUnavailable
		}
	}
	// 共享方向链使设备在不同内网口以及 IPv4 与 IPv6 之间共用一个限速桶.
	var body strings.Builder
	for _, dir := range []struct{ name, hook, mac string }{{"up", "ingress", "saddr"}, {"down", "egress", "daddr"}} {
		fmt.Fprintf(&body, " chain %s {\n", dir.name)
		for _, row := range rows {
			rate := row.Upload
			if dir.name == "down" {
				rate = row.Download
			}
			if rate == 0 {
				continue
			}
			// 每 Kbps 为 125 字节每秒. 留出聚合数据包所需的突发容量.
			fmt.Fprintf(&body, "  ether %s %s limit rate over %d bytes/second burst 65536 bytes counter drop\n", dir.mac, row.MAC, rate*125)
			rules.count++
		}
		body.WriteString(" }\n")
		for i, dev := range devices {
			hook := fmt.Sprintf("hook %s device %q", dir.hook, dev)
			rules.hooks = append(rules.hooks, hook)
			fmt.Fprintf(&body, " chain %s_%d {\n  type filter %s priority -300; policy accept;\n  ether type { ip, ip6 } jump %s\n }\n", dir.name, i, hook, dir.name)
		}
	}
	// 将规则与接口的摘要写入独立标记链, 已匹配时保留计数器与限速桶状态.
	key := sha256.Sum256([]byte(body.String()))
	rules.marker = fmt.Sprintf("chain %s%x", limitMarker, key[:12])
	rules.script += "table " + limitTable + " {\n " + rules.marker + " { }\n" + body.String() + "}\n"
	return rules, nil
}

func (r limitRules) active(table string) bool {
	if r.marker == "" {
		return table == ""
	}
	// nft 的设备名输出可能带引号. 先规范化空白和引号再核对每个方向的挂载点.
	table = strings.Join(strings.Fields(strings.ReplaceAll(table, `"`, "")), " ")
	if !strings.Contains(table, r.marker) || strings.Count(table, "limit rate over ") != r.count || strings.Count(table, " jump ") != len(r.hooks) {
		return false
	}
	for _, hook := range r.hooks {
		if !strings.Contains(table, strings.ReplaceAll(hook, `"`, "")+" ") {
			return false
		}
	}
	return true
}

func (c *Client) limitNFT(ctx context.Context, input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/nft", args...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var out statusBuffer
	cmd.Stdout = &out
	if c.run(cmd) != nil {
		return "", ErrLimitUnavailable
	}
	return string(out), nil
}

func (c *Client) currentLimitTable(ctx context.Context) (string, error) {
	table, err := c.limitNFT(ctx, "", "-n", "list", "table", "netdev", "capybara_limits")
	if err != nil {
		// 区分正常的首次使用与 nft 本身不可用.
		list, err := c.limitNFT(ctx, "", "list", "tables", "netdev")
		if err == nil && !strings.Contains(list, "table "+limitTable+"\n") {
			return "", nil
		}
		return "", ErrLimitUnavailable
	}
	if !strings.Contains(table, "chain "+limitMarker) {
		return "", ErrLimitUnavailable
	}
	return table, nil
}

func (c *Client) loadLimitRules(ctx context.Context, rules limitRules) bool {
	if _, err := c.limitNFT(ctx, rules.script, "-f", "-"); err != nil {
		return false
	}
	table, err := c.currentLimitTable(ctx)
	return err == nil && rules.active(table)
}
