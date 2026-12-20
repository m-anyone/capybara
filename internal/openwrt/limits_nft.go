package openwrt

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

const limitTable = "netdev capybara_limits"
const limitMarker = "cb_limits_v1_"

type limitRules struct {
	Script string   `json:"script"`
	Marker string   `json:"marker"`
	Hooks  []string `json:"hooks"`
	Count  int      `json:"count"`
}

var limitBuildCode = limitBuilder + `
let data = json(require("fs").stdin.read("all"));
printf("%J", limitRules(data.rows,data.devices));
`

type limitBuildInput struct {
	Rows    []DeviceLimit `json:"rows"`
	Devices []string      `json:"devices"`
}

// 系统事件与交互保存调用同一份 ucode 规则生成器. 保存前额外预检 nft 事务并回读.
func (c *Client) makeLimitRules(ctx context.Context, rows []DeviceLimit, devices []string) (limitRules, error) {
	if len(rows) == 0 {
		return limitRules{Script: "destroy table " + limitTable + "\n"}, nil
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
	var rules limitRules
	if err := c.runUCIScript(ctx, limitBuildCode, limitBuildInput{rows, devices}, &rules); err != nil ||
		!strings.HasPrefix(rules.Script, "destroy table "+limitTable+"\n") ||
		!strings.HasPrefix(rules.Marker, "chain "+limitMarker) || rules.Count == 0 || len(rules.Hooks) != len(devices)*2 {
		return limitRules{}, ErrLimitUnavailable
	}
	return rules, nil
}

func (r limitRules) active(table string) bool {
	if r.Marker == "" {
		return table == ""
	}
	// nft 的设备名输出可能带引号. 先规范化空白和引号再核对每个方向的挂载点.
	table = strings.Join(strings.Fields(strings.ReplaceAll(table, `"`, "")), " ")
	if !strings.Contains(table, r.Marker) || strings.Count(table, "limit rate over ") != r.Count || strings.Count(table, " jump ") != len(r.Hooks) {
		return false
	}
	for _, hook := range r.Hooks {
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

func (c *Client) planLimitRules(ctx context.Context, rows []DeviceLimit) (limitRules, bool, error) {
	var net limitNetwork
	var err error
	if len(rows) > 0 {
		net, err = c.limitNetwork(ctx)
		if err != nil {
			return limitRules{}, false, err
		}
	}
	rules, err := c.makeLimitRules(ctx, rows, net.Devices)
	if err != nil {
		return limitRules{}, false, err
	}
	table, err := c.currentLimitTable(ctx)
	if err != nil || rules.active(table) {
		return rules, false, err
	}
	_, err = c.limitNFT(ctx, rules.Script, "--check", "-f", "-")
	return rules, true, err
}

func (c *Client) loadLimitRules(ctx context.Context, rules limitRules) error {
	// nft 的返回与内核事务提交可能先后中断. 无论返回码如何, 以独立查询确认整张表.
	_, _ = c.limitNFT(ctx, rules.Script, "-f", "-")
	table, err := c.currentLimitTable(context.WithoutCancel(ctx))
	if err != nil {
		return ErrLimitPending
	}
	if !rules.active(table) {
		return ErrLimitUnavailable
	}
	return nil
}
