package openwrt

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestCPUSampling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		samples := []cpuTimes{{100, 200, 2}, {101, 207, 2}, {104, 208, 4}, {400, 500, 2}, {400, 510, 1}}
		s := cpuSampler{read: func() (cpuTimes, bool) {
			sample := samples[0]
			samples = samples[1:]
			return sample, true
		}}
		check := func(percent float64, cores int, wait time.Duration) {
			t.Helper()
			start := time.Now()
			if got := s.usage(t.Context()); got.percent == nil || *got.percent != percent || got.cores != cores {
				t.Fatalf("expected %g%% on %d cores, got %+v", percent, cores, got)
			}
			if elapsed := time.Since(start); elapsed != wait {
				t.Fatalf("sample took %v, want %v", elapsed, wait)
			}
		}
		check(12.5, 2, minSampleInterval)
		time.Sleep(5 * time.Second)
		check(75, 4, 0)
		// 从后台返回时仅用最近的两次采样计算, 避免把暂停期间的负载算入当前读数.
		time.Sleep(time.Minute)
		check(0, 1, minSampleInterval)
	})
}

func TestCPUConcurrentSampling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads := 0
		s := cpuSampler{read: func() (cpuTimes, bool) {
			reads++
			return cpuTimes{busy: uint64(reads), cores: 2}, true
		}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		canceled := make(chan cpuReading, 1)
		go func() { canceled <- s.usage(ctx) }()
		synctest.Wait()
		results := make(chan cpuReading, 4)
		for range cap(results) {
			go func() { results <- s.usage(t.Context()) }()
		}
		synctest.Wait()
		cancel()
		if got := <-canceled; got != (cpuReading{}) {
			t.Fatal("canceled request returned a reading")
		}
		for range cap(results) {
			if got := <-results; got.percent == nil || *got.percent != 100 || got.cores != 2 {
				t.Fatal("concurrent request missed the shared reading")
			}
		}
		if reads != 2 {
			t.Fatalf("expected two shared samples, got %d", reads)
		}
	})
}
