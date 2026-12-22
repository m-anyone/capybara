package proxy

import "strings"

const maxCustomRules = 512

// RuleEntry 保存弹窗打开时的规范地址, 分流方式和备注, 允许其它规则独立调整.
type RuleEntry struct {
	Mode   string `json:"mode"`
	Value  string `json:"value"`
	Remark string `json:"remark,omitempty"`
}

func validRuleRemark(s string) bool {
	return s == "" || strings.TrimSpace(s) == s && validText(s, 128)
}

func (r *Rules) entries(mode string) *[]string {
	switch mode {
	case "direct":
		return &r.Direct
	case "proxy":
		return &r.Proxy
	}
	return nil
}
