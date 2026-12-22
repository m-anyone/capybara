package tasks

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Definition struct {
	Name        string `json:"name"`
	Code        string `json:"code,omitempty"`
	Interpreter string `json:"interpreter"`
	Timeout     int    `json:"timeout"` // 分钟
	Plans       []Plan `json:"plans"`
}

type Plan struct {
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
	Cron    string `json:"cron"`
}

// 任务定义仅保存解释器标识, 手动运行和 cron 使用同一组绝对路径.
func InterpreterPath(key string) string {
	switch key {
	case "sh":
		return "/bin/sh"
	case "bash":
		return "/bin/bash"
	case "python3":
		return "/usr/bin/python3"
	}
	return ""
}

func (d Definition) Validate() error {
	switch {
	case !utf8.ValidString(d.Name) || strings.TrimSpace(d.Name) == "" ||
		utf8.RuneCountInString(d.Name) > 80 || strings.IndexFunc(d.Name, unicode.IsControl) >= 0:
		return errors.New("请填写 1 到 80 个字符的任务名称")
	case !utf8.ValidString(d.Code) || strings.TrimSpace(d.Code) == "" ||
		len(d.Code) > 64<<10 || strings.ContainsRune(d.Code, 0):
		return errors.New("请填写有效的脚本内容, 最大 64 KiB")
	case InterpreterPath(d.Interpreter) == "":
		return errors.New("请选择脚本解释器")
	case d.Timeout < 1 || d.Timeout > 1440:
		return errors.New("超时应为 1 到 1440 分钟")
	}
	_, err := Expressions(d.Plans)
	return err
}
