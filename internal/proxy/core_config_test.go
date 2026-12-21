package proxy

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func coreExample() Config {
	return Config{
		Version: recommended, Enabled: true, Secret: "test-secret",
		Subscriptions: []Subscription{
			{ID: "s1", URL: "https://a.example/nodes?key=test-only", AutoUpdate: true},
			{ID: "s2", URL: "https://b.example/nodes"},
		},
		Groups: []Group{
			{ID: "g1", Strategy: "fallback", Members: []Member{
				{Subscription: "s2", Node: "HK.*`(1)"},
				{Subscription: "s1", Node: "HK"},
				{Subscription: "s2", Node: "HK"},
			}},
			{ID: "g2", Strategy: "url-test", Members: []Member{{Subscription: "s1", Node: "旧节点"}}},
			{ID: "g3", Strategy: "url-test"},
		},
		Rules: Rules{Direct: []string{"local.example", "192.0.2.12"}, Proxy: []string{"service.example", "2001:db8::/32"}},
	}
}

func TestCoreTemplate(t *testing.T) {
	c := coreExample()
	data, err := buildConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Providers map[string]struct {
			Interval int
			Path     string
			Health   struct{ Enable bool } `json:"health-check"`
		} `json:"proxy-providers"`
		Groups []struct {
			Name, Type, Filter string
			Fallback           string `json:"empty-fallback"`
			Use, Proxies       []string
		} `json:"proxy-groups"`
		Subs          map[string][]string `json:"sub-rules"`
		Rules         []string
		Secret        string
		Controller    string `json:"external-controller"`
		RuleProviders map[string]struct {
			Payload  []string
			Interval int
		} `json:"rule-providers"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	if config.Controller != Controller || config.Secret != c.Secret || !reflect.DeepEqual(config.Rules, []string{"MATCH,REJECT"}) {
		t.Fatal("控制器认证或默认规则异常")
	}
	if provider := config.Providers["src-s1"]; provider.Interval != 86400 || !provider.Health.Enable || strings.Contains(provider.Path, "test-only") || config.Providers["src-s2"].Interval != 0 {
		t.Fatal(provider)
	}
	if len(config.Groups) != 5 || config.Groups[0].Fallback != "REJECT" || config.Groups[4].Proxies[0] != "DIRECT" {
		t.Fatal(config.Groups)
	}
	g := config.Groups[2]
	if g.Type != "fallback" || g.Fallback != "DIRECT" || g.Filter != "^s2:HK\\.\\*\\x60\\(1\\)\\z`^s1:HK\\z`^s2:HK\\z" || !reflect.DeepEqual(g.Use, []string{"src-s2", "src-s1"}) {
		t.Fatal(g)
	}
	if !reflect.DeepEqual(config.Subs["global-g1"], []string{"MATCH,g1"}) ||
		!reflect.DeepEqual(config.Subs["smart-s1"], []string{
			"RULE-SET,direct-domain,DIRECT", "RULE-SET,direct-ipcidr,DIRECT",
			"RULE-SET,proxy-domain,s1", "RULE-SET,proxy-ipcidr,s1",
			"RULE-SET,domain-cn,DIRECT", "RULE-SET,ip-cn,DIRECT", "MATCH,s1",
		}) {
		t.Fatal(config.Subs)
	}
	if config.RuleProviders["domain-cn"].Interval != 86400 || config.RuleProviders["proxy-domain"].Payload[0] != "+.service.example" ||
		config.RuleProviders["direct-ipcidr"].Payload[0] != "192.0.2.12/32" || config.RuleProviders["proxy-ipcidr"].Payload[0] != "2001:db8::/32" {
		t.Fatal(config.RuleProviders)
	}
	old := providerPath(c.Subscriptions[0])
	c.Subscriptions[0].URL += "changed"
	if providerPath(c.Subscriptions[0]) == old {
		t.Fatal("订阅地址更换后缓存路径重复")
	}
}

func TestCoreSeedRules(t *testing.T) {
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"domain-cn": "0b8c7c4d9773471991dd65737fdb16f3bf1baf2512c8b764d4c235318f01b7c6",
		"ip-cn":     "aa4ca144d92cb78fe57d5dec51a18968e09513cbd56e525cb994808ab272eab7",
	} {
		dst := filepath.Join(dir, name+".mrs")
		data, err := os.ReadFile(dst)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != want {
			t.Fatal(name, err)
		}
		if err = os.WriteFile(dst, []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = seedRules(dir); err != nil {
			t.Fatal(err)
		}
		if updated, _ := os.ReadFile(dst); string(updated) != "changed" {
			t.Fatal("本地规则已覆盖")
		}
	}
	next := t.TempDir()
	if err := os.Symlink("missing", filepath.Join(next, "domain-cn.mrs")); err != nil {
		t.Fatal(err)
	}
	if err := seedRules(next); err == nil {
		t.Fatal("规则路径冲突")
	}
}
