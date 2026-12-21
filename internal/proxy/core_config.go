package proxy

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

type coreMap map[string]any

const coreHealthURL = "https://www.gstatic.com/generate_204"

// 订阅 URL 变化后隔离旧缓存. 文件名中只含不透明的 ID 和摘要, 订阅凭证保留在私有配置.
func providerPath(s Subscription) string {
	key := sha256.Sum256([]byte(s.URL))
	return fmt.Sprintf("providers/%s-%x.yaml", s.ID, key[:8])
}

func providerConfig(s Subscription) (coreMap, error) {
	u, err := parseSubscriptionURL(s.URL)
	if err != nil {
		return nil, err
	}
	interval := 0
	if s.AutoUpdate {
		interval = dailyInterval
	}
	provider := coreMap{
		"type": "http", "proxy": "DIRECT", "url": s.URL, "path": "./" + providerPath(s),
		"interval": interval, "size-limit": 4 << 20,
		// 只引入节点, 每个节点带来源 ID 以区分不同订阅内的同名节点.
		"override":     coreMap{"additional-prefix": s.ID + ":", "interface-name": "", "routing-mark": 0, "dialer-proxy": ""},
		"exclude-type": "direct|reject|reject-drop|pass|dns|rematch",
		"filter":       `^(?=.*\S)[^\p{Cc}\uFFFD]{1,256}\z`,
		"health-check": coreMap{
			"enable": true, "url": coreHealthURL, "interval": 60, "timeout": 5000, "lazy": true, "expected-status": "204",
		},
	}
	if u.User != nil {
		// 凭据仅用于此订阅的下载请求. 缓存路径仍按原始链接计算, 更换账号时隔离旧节点.
		password, _ := u.User.Password()
		token := base64.StdEncoding.EncodeToString([]byte(u.User.Username() + ":" + password))
		u.User = nil
		provider["url"] = u.String()
		provider["header"] = map[string][]string{"Authorization": {"Basic " + token}}
	}
	return provider, nil
}

// Mihomo 按反引号分隔多个过滤式, 过滤式的先后顺序决定跨订阅的回退优先级.
// 锚定整个名称并转义分隔符, 防止名称里的特殊字符改变分组.
func nodeFilter(member Member) string {
	return "^" + member.Subscription + ":" + strings.ReplaceAll(regexp.QuoteMeta(member.Node), "`", `\x60`) + `\z`
}

func localGroup(g Group, providers coreMap) coreMap {
	var use, filters []string
	seen := map[string]bool{}
	for _, m := range g.Members {
		id := "src-" + m.Subscription
		if _, known := providers[id]; !known {
			continue
		}
		if !seen[id] {
			use = append(use, id)
			seen[id] = true
		}
		filters = append(filters, nodeFilter(m))
	}
	// Mihomo 校验配置时要求至少一个出口. 手动清空和订阅移除全部成员都按直连处理.
	if len(use) == 0 {
		return coreMap{"name": g.ID, "type": "select", "proxies": []string{"DIRECT"}}
	}
	return coreMap{
		"name": g.ID, "type": g.Strategy, "use": use,
		"filter": strings.Join(filters, "`"), "empty-fallback": "DIRECT",
	}
}

// 运行时由 OpenWrt 在 rules 前追加已核实来源地址的分派规则.
// 失去地址映射的报文拒绝处理, 避免意外套用另一台设备的出口.
func buildConfig(c Config) ([]byte, error) {
	rules, direct, proxy := coreRules(c.Rules)
	providers, subs := coreMap{}, coreMap{}
	groups := make([]coreMap, 0, len(c.Groups)+len(c.Subscriptions))
	for _, s := range c.Subscriptions {
		id := "src-" + s.ID
		provider, err := providerConfig(s)
		if err != nil {
			return nil, err
		}
		providers[id] = provider
		groups = append(groups, coreMap{"name": s.ID, "type": "url-test", "use": []string{id}, "empty-fallback": "REJECT"})
		addCoreTarget(subs, s.ID, direct, proxy)
	}
	for _, g := range c.Groups {
		groups = append(groups, localGroup(g, providers))
		addCoreTarget(subs, g.ID, direct, proxy)
	}
	return json.Marshal(coreMap{
		"mode": "rule", "ipv6": true, "log-level": "silent", "find-process-mode": "off",
		"external-controller": Controller, "secret": c.Secret,
		"tproxy-port": 19092, "allow-lan": true, "bind-address": "*",
		"proxy-providers": providers, "proxy-groups": groups, "rule-providers": rules,
		"sub-rules": subs, "rules": []string{"MATCH,REJECT"},
		// 保留本地 dnsmasq 和原目标地址. 嗅探只补全分流匹配所需的域名.
		"dns": coreMap{"enable": true, "listen": "[::]:19053", "ipv6": true,
			"enhanced-mode": "redir-host", "nameserver": []string{"127.0.0.1:53"}, "default-nameserver": []string{"127.0.0.1:53"}},
		"sniffer": coreMap{
			"enable": true, "force-dns-mapping": true, "parse-pure-ip": true,
			"override-destination": false,
			"sniff": coreMap{
				"HTTP": coreMap{"ports": []string{"80", "8080-8880"}},
				"TLS":  coreMap{"ports": []string{"443", "8443"}},
				"QUIC": coreMap{"ports": []string{"443", "8443"}},
			},
		},
	})
}
