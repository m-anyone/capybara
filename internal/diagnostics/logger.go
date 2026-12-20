// Package diagnostics 让 HTTP 请求和后台任务共用一套只含预定义字段的日志.
package diagnostics

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"
)

const DebugDuration = 30 * time.Minute

// procd 将标准输出和标准错误分别交给 logd. 每行 JSON 中保留完整的四级日志级别.
var Default = New(os.Stdout, os.Stderr)

type Service struct {
	normal, severe *slog.Logger
	mu             sync.Mutex
	until          time.Time
	now            func() time.Time
}

func New(out, errOut io.Writer) *Service {
	s := &Service{now: time.Now}
	opts := &slog.HandlerOptions{Level: s, ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Time(slog.TimeKey, a.Value.Time().UTC())
		}
		return a
	}}
	s.normal = slog.New(slog.NewJSONHandler(out, opts))
	s.severe = slog.New(slog.NewJSONHandler(errOut, opts))
	return s
}

// 每次写日志时核对单调时钟. 关闭浏览器或修改路由器时区后调试模式仍按时失效.
func (s *Service) Level() slog.Level {
	if _, until := s.Status(); until != nil {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

func (s *Service) Status() (time.Time, *time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status(s.now())
}

func (s *Service) status(now time.Time) (time.Time, *time.Time) {
	if !now.Before(s.until) {
		return now.UTC(), nil
	}
	until := s.until.UTC()
	return now.UTC(), &until
}

// 在同一把锁内核对截止时间, 应用开关并返回最新状态. 重复开启沿用原有截止时间.
func (s *Service) SetDebug(expected *time.Time, enabled bool) (time.Time, *time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	active := now.Before(s.until)
	if enabled != active {
		// 旧倒计时已到期时视为关闭. 关闭正在运行的调试时段须与页面见到的截止时间一致.
		matches := expected != nil && expected.Equal(s.until)
		if !matches && (active || expected != nil && expected.After(now)) {
			current, until := s.status(now)
			return current, until, false
		}
		if enabled {
			s.until = now.Add(DebugDuration)
		} else {
			s.until = time.Time{}
		}
	}
	current, until := s.status(now)
	return current, until, true
}

type loggerKey struct{}
type requestKey struct{}

func (s *Service) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, loggerKey{}, s)
}

func WithLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, &Service{normal: logger, severe: logger})
}

// 使用单独生成的随机编号, 和登录会话分离.
func NewRequest(ctx context.Context) context.Context {
	var raw [8]byte
	rand.Read(raw[:])
	return context.WithValue(ctx, requestKey{}, hex.EncodeToString(raw[:]))
}
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

func Elapsed(start time.Time) slog.Attr {
	return slog.Int64("durationMs", time.Since(start).Milliseconds())
}
func Reason(code string) slog.Attr { return slog.String("reason", code) }
func ExitCode(err error) slog.Attr {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ProcessState != nil {
		return slog.Int("exitCode", exit.ExitCode())
	}
	return slog.Attr{}
}
func Debug(ctx context.Context, action, result string, attrs ...slog.Attr) {
	emit(ctx, slog.LevelDebug, action, result, attrs)
}
func Info(ctx context.Context, action, result string, attrs ...slog.Attr) {
	emit(ctx, slog.LevelInfo, action, result, attrs)
}
func Warn(ctx context.Context, action, result string, attrs ...slog.Attr) {
	emit(ctx, slog.LevelWarn, action, result, attrs)
}
func Error(ctx context.Context, action, result string, attrs ...slog.Attr) {
	emit(ctx, slog.LevelError, action, result, attrs)
}

func emit(ctx context.Context, level slog.Level, action, result string, attrs []slog.Attr) {
	service, _ := ctx.Value(loggerKey{}).(*Service)
	if service == nil {
		service = Default
	}
	logger := service.normal
	if level == slog.LevelError {
		logger = service.severe
	}
	if !logger.Enabled(ctx, level) {
		return
	}
	entry := Entry{Action: action, Result: result, RequestID: RequestID(ctx)}
	for _, a := range attrs {
		entry.add(a)
	}
	if !entry.describe() {
		return
	}
	logger.LogAttrs(ctx, level, entry.Message, entry.attributes()...)
}
