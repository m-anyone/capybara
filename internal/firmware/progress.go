package firmware

import (
	"bytes"
	"strconv"
	"strings"
	"sync/atomic"
)

type Progress struct {
	Size       int64
	QueueAhead *int
}

// owut 把构建状态和本机配置写到同一输出流. 只识别队列数字和过载信号,
// 每行最多缓存 512 字节. os/exec 将相同的 stdout 和 stderr 写入器串行调用.
type buildLog struct {
	line       []byte
	ahead      atomic.Pointer[int]
	overloaded bool
}

func (l *buildLog) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		line, rest, complete := bytes.Cut(p, []byte{'\n'})
		l.line = append(l.line, line[:min(len(line), 512-len(l.line))]...)
		if complete {
			l.parse(string(l.line))
			l.line = l.line[:0]
		}
		p = rest
	}
	return n, nil
}

func (l *buildLog) parse(line string) {
	if strings.Contains(line, "Build failed with status 529") || strings.Contains(line, "server overload, queue contains too many build requests") {
		l.overloaded = true
	}
	_, status, ok := strings.Cut(line, "Status:")
	if !ok {
		return
	}
	if value, ok := strings.CutPrefix(strings.TrimSpace(status), "queued - "); ok {
		count, found := strings.CutSuffix(value, " ahead of you")
		if n, err := strconv.Atoi(count); found && err == nil && n >= 0 {
			l.ahead.Store(&n)
			return
		}
	}
	l.ahead.Store(nil)
}
