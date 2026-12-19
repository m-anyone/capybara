package openwrt

import (
	_ "embed"
	"strconv"
	"strings"
)

const (
	AccessTablePath = "/etc/capybara-access-table.nft"
	accessInputPath = "/etc/capybara-access-input.nft"
	accessHookPath  = "/etc/hotplug.d/iface/94-capybara-access"
	AccessKeepPath  = "/lib/upgrade/keep.d/capybara-access"
	accessTable     = "chain capybara_access { counter drop; }\n"
	inputPrefix     = "tcp dport { 80, 443"
	inputSuffix     = " } jump capybara_access comment \"capybara-access-v1\"\n"
)

var AccessAssetPaths = []string{AccessTablePath, accessInputPath, accessHookPath, AccessKeepPath}

//go:embed access/rules.uc
var accessRuleCode string

//go:embed access/apply.uc
var accessApplyCode string

// 初始链只拒绝管理端口. fw4 运行脚本后, 按有线桥成员和各独立 WiFi 的 UCI 权限放行.
// 热插拔和防火墙重载均使用同一个系统脚本, 互斥锁覆盖读配置到 nft 原子提交.
var accessHook = `#!/bin/sh
# capybara-access-v1
(
    /usr/bin/ucode - <<'CAPYBARA_ACCESS'
let fs = require("fs"), cfg = require("uci").cursor();
let lockPath = "/var/run/capybara-access.lock";
let entry = fs.lstat(lockPath);
if (entry && entry.type !== "file") exit(1);
let lock = fs.open(lockPath, "a", 384);
if (!lock || !lock.lock("x")) exit(1);
` + wifiPolicyCode + accessRuleCode + accessApplyCode + `
CAPYBARA_ACCESS
) || logger -t capybara-access 'Failed to apply management access'
`

func accessInput(ports string) string {
	return "tcp dport { " + strings.ReplaceAll(ports, " ", ", ") + inputSuffix
}

func accessFiles(ports string) map[string]string {
	return map[string]string{
		AccessTablePath: accessTable, accessInputPath: accessInput(ports),
		accessHookPath: accessHook, AccessKeepPath: strings.Join(AccessAssetPaths, "\n") + "\n",
	}
}

// 恢复时仅接受内置访问规则和规范的数字端口, 禁止归档附加其它 nft 表达式.
func ValidAccessAsset(path string, content []byte) bool {
	if path != accessInputPath {
		expected, ok := accessFiles("80 443")[path]
		return ok && expected == string(content)
	}
	s := string(content)
	if s == accessInput("80 443") {
		return true
	}
	port := strings.TrimSuffix(strings.TrimPrefix(s, inputPrefix+", "), inputSuffix)
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n != 0 && n != 80 && n != 443 && s == accessInput("80 443 "+strconv.Itoa(int(n)))
}
