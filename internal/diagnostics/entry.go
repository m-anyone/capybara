package diagnostics

import (
	"log/slog"
	"regexp"
	"strings"
	"time"
)

type Entry struct {
	Time       time.Time `json:"time"`
	Level      string    `json:"level"`
	Module     string    `json:"module"`
	Action     string    `json:"action"`
	Result     string    `json:"result"`
	Message    string    `json:"message"`
	RequestID  string    `json:"requestId,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	DurationMs *int64    `json:"durationMs,omitempty"`
	Status     int64     `json:"status,omitempty"`
	Count      int64     `json:"count,omitempty"`
	ExitCode   *int64    `json:"exitCode,omitempty"`
	Version    string    `json:"version,omitempty"`
	SizeBytes  *int64    `json:"sizeBytes,omitempty"`
}

var idPattern = regexp.MustCompile("^[0-9a-f]{16}$")
var versionPattern = regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+$")

// 只复制定义过的标量, 丢弃请求正文、自由格式错误和系统命令输出.
func (e *Entry) add(a slog.Attr) {
	if a.Value.Kind() == slog.KindString {
		switch a.Key {
		case "reason":
			e.Reason = a.Value.String()
		case "version":
			e.Version = a.Value.String()
		}
		return
	}
	if a.Value.Kind() != slog.KindInt64 {
		return
	}
	n := a.Value.Int64()
	switch a.Key {
	case "durationMs":
		e.DurationMs = &n
	case "status":
		e.Status = n
	case "count":
		e.Count = n
	case "exitCode":
		e.ExitCode = &n
	case "sizeBytes":
		e.SizeBytes = &n
	}
}

func (e *Entry) describe() bool {
	if actions[e.Action] == "" || results[e.Result] == "" {
		return false
	}
	e.Module, _, _ = strings.Cut(e.Action, ".")
	e.Message = actions[e.Action] + results[e.Result]
	if text := reasons[e.Reason]; text != "" {
		e.Message += ", " + text
	} else {
		e.Reason = ""
	}
	if !idPattern.MatchString(e.RequestID) {
		e.RequestID = ""
	}
	if e.Version != "开发版" && (len(e.Version) > 48 || !versionPattern.MatchString(e.Version)) {
		e.Version = ""
	}
	if e.Status < 100 || e.Status > 599 {
		e.Status = 0
	}
	if e.Count < 0 {
		e.Count = 0
	}
	if e.DurationMs != nil && *e.DurationMs < 0 {
		e.DurationMs = nil
	}
	if e.SizeBytes != nil && *e.SizeBytes < 0 {
		e.SizeBytes = nil
	}
	if e.ExitCode != nil && (*e.ExitCode < -1 || *e.ExitCode > 255) {
		e.ExitCode = nil
	}
	return true
}

func (e Entry) attributes() []slog.Attr {
	a := []slog.Attr{slog.String("module", e.Module), slog.String("action", e.Action), slog.String("result", e.Result)}
	if e.RequestID != "" {
		a = append(a, slog.String("requestId", e.RequestID))
	}
	if e.Reason != "" {
		a = append(a, Reason(e.Reason))
	}
	if e.Status > 0 {
		a = append(a, slog.Int64("status", e.Status))
	}
	if e.Count > 0 {
		a = append(a, slog.Int64("count", e.Count))
	}
	if e.DurationMs != nil {
		a = append(a, slog.Int64("durationMs", *e.DurationMs))
	}
	if e.ExitCode != nil {
		a = append(a, slog.Int64("exitCode", *e.ExitCode))
	}
	if e.SizeBytes != nil {
		a = append(a, slog.Int64("sizeBytes", *e.SizeBytes))
	}
	if e.Version != "" {
		a = append(a, slog.String("version", e.Version))
	}
	return a
}
