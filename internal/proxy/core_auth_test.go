package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 用真实内核向仅支持 Basic Auth 的回环订阅发起首次下载, 定时刷新和手动刷新.
func TestCoreMihomoSubscriptionAuth(t *testing.T) {
	binary := os.Getenv("CAPYBARA_TEST_MIHOMO")
	if binary == "" {
		t.Skip("设置 CAPYBARA_TEST_MIHOMO 运行内核集成测试")
	}
	dir := t.TempDir()
	if err := seedRules(dir); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	var deny atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "reader@example.org" || password != "p@ss:+/%" || r.RequestURI != "/a%2Fb?key=A+B%2F" {
			t.Error("订阅认证或请求地址不匹配")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if deny.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		requests.Add(1)
		json.NewEncoder(w).Encode(coreMap{"proxies": []coreMap{{"name": "local", "type": "http", "server": "127.0.0.1", "port": 1}}})
	}))
	t.Cleanup(server.Close)
	raw := strings.Replace(server.URL, "://", "://reader%40example.org:p%40ss%3A+%2F%25@", 1) + "/a%2Fb?key=A+B%2F"
	sub := Subscription{ID: "s1", URL: raw, AutoUpdate: true}
	c := Config{Enabled: true, Version: recommended, Secret: "test-secret", Subscriptions: []Subscription{sub}}
	cfg := runtimeTemplate(t, c)
	provider := cfg["proxy-providers"].(map[string]any)["src-s1"].(map[string]any)
	// 只缩短测试配置中的更新周期.
	provider["interval"] = 1
	provider["health-check"] = coreMap{"enable": false}
	ctx, cancel := context.WithTimeout(t.Context(), 16*time.Second)
	defer cancel()
	api, _ := launchLocalCore(ctx, t, binary, dir, c, cfg)
	initial := requests.Load()
	for requests.Load() <= initial || requests.Load() < 2 {
		select {
		case <-ctx.Done():
			t.Fatal("定时刷新未触发")
		case <-time.After(100 * time.Millisecond):
		}
	}
	count := requests.Load()
	if err := api.act(ctx, c, "refresh", sub.ID); err != nil || requests.Load() <= count {
		t.Fatal("手动刷新失败", err)
	}
	deny.Store(true)
	if err := api.act(ctx, c, "refresh", sub.ID); err == nil || strings.Contains(err.Error(), "reader") || strings.Contains(err.Error(), "p%40ss") {
		t.Fatal("认证失败提示异常")
	}
	var p coreProvider
	if !api.call(ctx, http.MethodGet, "/providers/proxies/src-s1", &p) || len(p.Proxies) != 1 || p.Proxies[0].Name != "s1:local" {
		t.Fatal("认证失败后应保留已加载的节点")
	}
}
