package server

import (
	"net/http"
	"sync"
	"time"
)

// 高频读取失败首条立即输出, 连续相同错误每分钟汇总一次, 恢复后报告累计次数.
// 键来自固定动作表, 避免用户输入造成无界增长.
type repeats struct {
	mu       sync.Mutex
	byAction map[string]repeated
}
type repeated struct {
	status, total, pending int
	last                   time.Time
	logID                  string
}

func (g *repeats) record(action string, status int, now time.Time, id string) (string, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	prev := g.byAction[action]
	if status == 0 {
		delete(g.byAction, action)
		// 参数校验和身份校验属于单次请求, 后续成功只表示这次输入有效.
		if prev.status >= 500 || prev.status == http.StatusFailedDependency || prev.status == http.StatusTooManyRequests ||
			(action == "traffic.read" && (prev.status == http.StatusConflict || prev.status == http.StatusPreconditionFailed)) {
			return "", prev.total
		}
		return "", 0
	}
	if g.byAction == nil {
		g.byAction = make(map[string]repeated)
	}
	if prev.status != status {
		prev = repeated{status: status}
	}
	prev.total++
	prev.pending++
	n := 0
	if prev.last.IsZero() || now.Sub(prev.last) >= time.Minute {
		n = prev.pending
		prev.last, prev.pending, prev.logID = now, 0, id
	}
	g.byAction[action] = prev
	return prev.logID, n
}
