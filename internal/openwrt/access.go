package openwrt

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"
	"time"
)

var ErrManagementAccess = errors.New("openwrt: management firewall unavailable")

//go:embed access/includes.uc
var accessIncludes string

var accessIncludeCode = wifiZoneSpec + accessIncludes

type accessRegistration struct {
	Added    []string `json:"added"`
	Previous map[string]struct {
		Ports  string `json:"ports"`
		Target string `json:"target"`
	} `json:"previous"`
}

type accessRequest struct {
	Ports string              `json:"ports"`
	Undo  *accessRegistration `json:"undo,omitempty"`
	Check bool                `json:"check,omitempty"`
}

// 在提供 HTTP 服务前完成访问控制. 失败时保持管理程序关闭, 通过有线 SSH 处理冲突.
func (c *Client) EnsureManagementAccess(ctx context.Context) error {
	return c.ensureManagementAccess(ctx, "")
}

func (c *Client) ensureManagementAccess(ctx context.Context, root string) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	assets := accessChanges{root: root, files: accessFiles(c.managementPorts)}
	if err := assets.install(); err != nil {
		assets.undo()
		return ErrManagementAccess
	}
	req := accessRequest{Ports: c.managementPorts}
	var reg accessRegistration
	if c.runUCIScript(ctx, accessIncludeCode, req, &reg) != nil {
		assets.undo()
		return ErrManagementAccess
	}
	firewallChanged := len(reg.Added) != 0 || len(reg.Previous) != 0
	changed := firewallChanged || len(assets.added) != 0 || len(assets.previous) != 0
	// 重复启动时直接复用已生效的防火墙. 首次安装或规则漂移时先预检再应用.
	if !changed && c.checkManagement(ctx, "", false) == nil {
		c.accessReady = true
		return nil
	}
	_, err := c.localCommand(ctx, "/sbin/fw4", "check")
	attempted := err == nil
	if attempted {
		_, err = c.localCommand(ctx, "/sbin/fw4", "-q", "reload")
	}
	if err == nil && c.checkManagement(ctx, "", false) == nil {
		c.accessReady = true
		return nil
	}
	if changed {
		undo, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer stop()
		req.Undo = &reg
		if firewallChanged && c.runUCIScript(undo, accessIncludeCode, req, nil) != nil {
			return ErrManagementAccess
		}
		assets.undo()
		if attempted {
			_, _ = c.localCommand(undo, "/sbin/fw4", "-q", "reload")
			// 首次安装回滚时仅回收带受管标记的临时来源表.
			if len(reg.Added) == 3 {
				table, e := c.localCommand(undo, "/usr/sbin/nft", "list", "table", "inet", "capybara_wire")
				if e == nil && strings.Contains(table, "chain cb_access_v1 ") {
					_, _ = c.localCommand(undo, "/usr/sbin/nft", "delete", "table", "inet", "capybara_wire")
				}
			}
		}
	}
	return ErrManagementAccess
}

// 自定义监听端口在 nft 回读时可能重新排序. 核对完整的端口集合和规则优先级.
func accessEntryMatches(input, ports string) bool {
	const target = `jump capybara_access comment "capybara-access-v1"`
	if strings.Count(input, target) != 1 {
		return false
	}
	for line := range strings.Lines(input) {
		if strings.Contains(line, "ct state") {
			return false
		}
		prefix, _, found := strings.Cut(line, target)
		if !found {
			continue
		}
		prefix = strings.TrimSpace(prefix)
		if !strings.HasPrefix(prefix, "tcp dport { ") || !strings.HasSuffix(prefix, " }") {
			return false
		}
		got := strings.Split(strings.TrimSuffix(strings.TrimPrefix(prefix, "tcp dport { "), " }"), ", ")
		want := strings.Fields(ports)
		slices.Sort(got)
		slices.Sort(want)
		return slices.Equal(got, want)
	}
	return false
}

const (
	accessDeny = `drop comment "cb-deny-v4"`
	sshEntry   = `iifname "br-cbw*" jump capybara_ssh comment "capybara-ssh-v1"`
)

// SSH 只在独立 WiFi 的入口检查. 确认开关在已建立的连接放行前生效.
func sshEntryMatches(input string) bool {
	if strings.Count(input, "jump capybara_ssh ") != 1 {
		return false
	}
	for line := range strings.Lines(input) {
		if strings.Contains(line, "ct state") {
			return false
		}
		if strings.TrimSpace(line) == sshEntry {
			return true
		}
	}
	return false
}

// 入口必须位于 established 之前. 核对端口集合, 有线入口和当前脚本版本.
func (c *Client) managementRules(ctx context.Context, deny string) (string, error) {
	read := func(chain string) (string, error) {
		return c.localCommand(ctx, "/usr/sbin/nft", "-n", "list", "chain", "inet", "fw4", chain)
	}
	input, err := read("input")
	if err != nil || !accessEntryMatches(input, c.managementPorts) || deny == accessDeny && !sshEntryMatches(input) {
		return "", ErrManagementAccess
	}
	// 脚本已写入但 fw4 重载前中断时, 上版运行标记会触发重新加载.
	rules, err := read("capybara_access")
	if err != nil || !strings.Contains(rules, `accept comment "cb-wired"`) || !strings.Contains(rules, deny) {
		return "", ErrManagementAccess
	}
	return rules, nil
}

// 逐次检查对应 WiFi 的授权, 使关闭开关也能撤回既有连接.
func (c *Client) checkManagement(ctx context.Context, name string, admin bool) error {
	rules, err := c.managementRules(ctx, accessDeny)
	if err != nil {
		return err
	}
	if name != "" && strings.Contains(rules, `accept comment "cb-wifi-br-`+name+`"`) != admin {
		return ErrManagementAccess
	}
	return nil
}
