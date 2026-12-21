package proxy

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestSubscriptionBasicAuth(t *testing.T) {
	m := isolated(t)
	const raw = "https://reader%40example.org:p%40ss%2F%23%25%3A+%E9%9B%AA@[2001:db8::1]:8443/a%2Fb?key=A+B%2F"
	const clean = "https://[2001:db8::1]:8443/a%2Fb?key=A+B%2F"
	submit(t, m, Command{Action: "subscription", Name: "测试", URL: raw})
	original := snapshotState(t, m).Subscriptions[0]
	edit := Command{Action: "subscription", ID: original.ID, Revision: original.Revision, Name: "改名"}
	submit(t, m, edit)
	c, _, err := m.load()
	if err != nil || c.Subscriptions[0].URL != raw {
		t.Fatal("编辑时应沿用原地址和凭据", err)
	}
	sub := c.Subscriptions[0]
	plain := Subscription{ID: "plain", URL: clean}
	c.Subscriptions = append(c.Subscriptions, plain)
	data, err := buildConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	var runtime struct {
		Providers map[string]struct {
			URL      string
			Header   http.Header
			Interval int
		} `json:"proxy-providers"`
	}
	if err := json.Unmarshal(data, &runtime); err != nil {
		t.Fatal(err)
	}
	protected := runtime.Providers["src-"+sub.ID]
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("reader@example.org:p@ss/#%:+雪"))
	if protected.URL != clean || protected.Header.Get("Authorization") != auth || protected.Interval != dailyInterval {
		t.Fatal("订阅请求的认证, 路径或更新间隔有误")
	}
	if p := runtime.Providers["src-plain"]; p.URL != clean || len(p.Header) != 0 {
		t.Fatal("普通订阅继承了其他订阅的认证信息")
	}
	state := snapshotState(t, m)
	public, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"reader", "p%40ss", "p@ss", "key=A", auth} {
		if strings.Contains(string(public), secret) {
			t.Fatal("代理状态包含订阅凭据")
		}
	}
	edit.Revision = state.Subscriptions[0].Revision
	edit.URL = strings.Replace(raw, "p%40ss", "new", 1)
	submit(t, m, edit)
	c, _, err = m.load()
	if err != nil || providerPath(c.Subscriptions[0]) == providerPath(sub) || !errors.Is(m.Check(edit), ErrChanged) {
		t.Fatal("更换密码后应隔离旧缓存并拒绝过期编辑", err)
	}
}

func TestSubscriptionInvalidAuth(t *testing.T) {
	for _, value := range []string{"", "user", ":private", "us%3Aer:private", "user%00:private", "user:private%0A", "user:private%xx"} {
		raw := "https://" + value + "@example.org/sub"
		var c Config
		err := c.edit(Command{Action: "subscription", Name: "输入异常", URL: raw})
		if err == nil || strings.Contains(err.Error(), "private") || len(c.Subscriptions) != 0 {
			t.Fatal("异常凭据应被拒绝, 错误提示应脱敏")
		}
	}
}
