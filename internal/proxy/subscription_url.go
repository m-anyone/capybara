package proxy

import (
	"errors"
	"net/url"
	"strings"
	"unicode"
)

// 创建, 加载和生成 Mihomo 配置时共用校验. 解析器错误可能带有完整地址, 仅返回固定提示.
func parseSubscriptionURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || (u.Scheme != "https" && u.Scheme != "http") ||
		u.Hostname() == "" || u.Fragment != "" || strings.ContainsAny(raw, " \t\r\n") {
		return nil, errors.New("请填写完整的 HTTP 或 HTTPS 订阅地址")
	}
	if u.User != nil {
		// net/url 已解码用户名和密码. Basic Auth 以首个冒号分隔两者, 密码可含冒号.
		user := u.User.Username()
		password, present := u.User.Password()
		if user == "" || !present || strings.Contains(user, ":") ||
			strings.IndexFunc(user, unicode.IsControl) >= 0 || strings.IndexFunc(password, unicode.IsControl) >= 0 {
			return nil, errors.New("请检查订阅地址中的用户名和密码, 格式为 https://user:password@example.com/sub")
		}
	}
	return u, nil
}
