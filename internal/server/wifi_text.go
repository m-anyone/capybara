package server

import (
	"encoding/json"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"capybara/internal/openwrt"
)

// WiFi 设置, 设备别名和拉黑备注共用严格的字符串解码, 空白和长度由各自的字段校验处理.
type wifiText string

func (s *wifiText) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] != '"' || !validWiFiTextEncoding(data) {
		return openwrt.ErrInvalidWiFi
	}
	return json.Unmarshal(data, (*string)(s))
}

// encoding/json 会将非法 UTF-8 和孤立代理项静默转为 U+FFFD.
// 对已通过 JSON 语法检查的字符串验证转义对, 保留用户输入的原始字符.
func validWiFiTextEncoding(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		v, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		i += 4
		if !utf16.IsSurrogate(rune(v)) {
			continue
		}
		if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
			return false
		}
		w, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if utf16.DecodeRune(rune(v), rune(w)) == utf8.RuneError {
			return false
		}
		i += 6
	}
	return true
}
