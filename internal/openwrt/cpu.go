package openwrt

import (
	"context"
	"sync"
	"time"
)

type cpuReading struct {
	percent *float64
	cores   int
}

// 同一台路由器的状态请求共用最近一次采样, 核心数和使用率一起更新.
type cpuSampler struct {
	mu      sync.Mutex
	read    func() (cpuTimes, bool)
	at      time.Time
	last    cpuTimes
	reading cpuReading
}

func (s *cpuSampler) usage(ctx context.Context) cpuReading {
	return sampleUsage(ctx, s.sample)
}

func (s *cpuSampler) sample() (cpuReading, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	elapsed := time.Since(s.at)
	if elapsed < minSampleInterval {
		if s.reading.percent != nil {
			return s.reading, 0
		}
		return cpuReading{}, minSampleInterval - elapsed
	}
	curr, ok := s.read()
	if !ok {
		return cpuReading{}, 0
	}
	prev := s.last
	s.last, s.at = curr, time.Now()
	// 首次访问或长时间暂停后重新建立基准, 返回近期的 CPU 活动.
	if elapsed > maxSampleInterval {
		s.reading = cpuReading{}
		return cpuReading{}, minSampleInterval
	}
	s.reading = cpuReading{percent: cpuPercent(prev, curr), cores: curr.cores}
	return s.reading, 0
}
