package backup

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"capybara/internal/openwrt"
)

type Summary struct {
	openwrt.FirmwareIdentity
	Files int `json:"files"`
}

type marker struct {
	Format   string                   `json:"format"`
	Version  int                      `json:"version"`
	Identity openwrt.FirmwareIdentity `json:"identity"`
}

var release = regexp.MustCompile(`^([0-9]+\.[0-9]+)(\.[0-9]+)?(-rc[0-9]+)?$`)

// 稳定固件允许同一主次版本内的补丁升级. 快照固件按完整版本匹配.
func series(id openwrt.FirmwareIdentity) string {
	for _, field := range []string{id.Board, id.Target, id.Model, id.Version} {
		if field == "" || strings.TrimSpace(field) != field || !utf8.ValidString(field) || strings.IndexFunc(field, unicode.IsControl) >= 0 {
			return ""
		}
	}
	if id.Version == "SNAPSHOT" || strings.HasSuffix(id.Version, "-SNAPSHOT") {
		return id.Version
	}
	if parts := release.FindStringSubmatch(id.Version); parts != nil {
		return parts[1]
	}
	return ""
}

// gzip 注释只能容纳 Latin-1, 非 ASCII 机型使用 JSON 的 UTF-16 转义.
// 标记只用于检查兼容性. 归档的信任来源仍由执行恢复的管理员确认.
func comment(id openwrt.FirmwareIdentity) string {
	data, _ := json.Marshal(marker{"capybara-openwrt", 1, id})
	var out strings.Builder
	for _, unit := range utf16.Encode([]rune(string(data))) {
		if unit < 128 {
			out.WriteByte(byte(unit))
		} else {
			fmt.Fprintf(&out, `\u%04x`, unit)
		}
	}
	return out.String()
}

func identify(raw string, target openwrt.FirmwareIdentity, exporting bool) (openwrt.FirmwareIdentity, error) {
	want := series(target)
	if want == "" {
		return openwrt.FirmwareIdentity{}, ErrInvalid
	}
	if exporting {
		return target, nil
	}
	var m marker
	// 本项目统一编码, 比较原文可同时排除重复字段和未知格式.
	if json.Unmarshal([]byte(raw), &m) != nil || comment(m.Identity) != raw || series(m.Identity) == "" {
		return openwrt.FirmwareIdentity{}, ErrInvalid
	}
	if m.Identity.Board != target.Board || m.Identity.Target != target.Target || series(m.Identity) != want {
		return openwrt.FirmwareIdentity{}, ErrIncompatible
	}
	return m.Identity, nil
}
