package diagnostics

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

const RecentLimit = 200

// logread 按整个系统的条数实施 -l, 因此先按进程标签筛选再保留最近 200 条.
func Read(ctx context.Context) ([]Entry, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/sbin/logread", "-e", "capybara")
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	entries, readErr := recent(output)
	if readErr != nil {
		cancel()
	}
	if err = cmd.Wait(); err != nil {
		return nil, err
	}
	return entries, readErr
}

// 严格匹配 logread 的时间、设施和 procd 进程前缀. 跳过其它进程引用的日志文本.
var prefix = regexp.MustCompile(`^[A-Za-z]{3} [A-Za-z]{3} +[0-9]{1,2} [0-9]{2}:[0-9]{2}:[0-9]{2} [0-9]{4} (daemon|user)\.(info|err) capybara\[[0-9]+\]: `)

func parseLine(line []byte) (Entry, bool) {
	tag := prefix.Find(line)
	var e Entry
	if tag == nil || json.Unmarshal(line[len(tag):], &e) != nil || e.Time.IsZero() {
		return Entry{}, false
	}
	switch e.Level {
	case "DEBUG", "INFO", "WARN", "ERROR":
	default:
		return Entry{}, false
	}
	// 重新构建文案和模块, 只返回已知事件的安全字段.
	if !strings.HasPrefix(e.Action, e.Module+".") || !e.describe() {
		return Entry{}, false
	}
	e.Time = e.Time.UTC()
	return e, true
}

func recent(r io.Reader) ([]Entry, error) {
	b := bufio.NewReaderSize(r, 4096)
	records := make([]Entry, 0, RecentLimit)
	next := 0
	for {
		line, err := b.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			for err == bufio.ErrBufferFull {
				_, err = b.ReadSlice('\n')
			}
		} else if entry, ok := parseLine(line); ok {
			if len(records) < RecentLimit {
				records = append(records, entry)
			} else {
				records[next] = entry
				next = (next + 1) % RecentLimit
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	// 同一毫秒内的事件沿用 logd 写入顺序, 最新事件优先.
	slices.Reverse(records[:next])
	slices.Reverse(records[next:])
	slices.SortStableFunc(records, func(a, b Entry) int { return b.Time.Compare(a.Time) })
	return records, nil
}
