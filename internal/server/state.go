package server

import (
	"sync"
	"time"
)

// 限流计数只保留一分钟, 避免每次错误登录都写入闪存.
type state struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}

// 在调用 rpcd 前预留尝试次数, 同时限制并发登录和来源表的大小.
func (s *state) allow(ip string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for source, attempts := range s.attempts {
		for len(attempts) > 0 && now.Sub(attempts[0]) >= time.Minute {
			attempts = attempts[1:]
		}
		if len(attempts) == 0 {
			delete(s.attempts, source)
		} else {
			s.attempts[source] = attempts
		}
	}
	if len(s.attempts[ip]) >= 5 || (len(s.attempts) >= 512 && s.attempts[ip] == nil) {
		return false
	}
	s.attempts[ip] = append(s.attempts[ip], now)
	return true
}

func (s *state) clear(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.attempts, ip)
}
