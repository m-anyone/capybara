package openwrt

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestParseWANBytes(t *testing.T) {
	const data = `Inter-|   Receive                                                |  Transmit
      eth1: 91 1 2 3 4 5 6 7 92 9 10 11 12 13 14 15
 pppoe-wan: 9007199254740993 1 2 3 4 5 6 7 4294967297 9 10 11 12 13 14 15
`
	got, ok := parseWANBytes(strings.NewReader(data), "pppoe-wan")
	if !ok || got != (wanBytes{rx: 9007199254740993, tx: 4294967297}) {
		t.Fatalf("WAN bytes: %+v, %v", got, ok)
	}
	for _, input := range []string{
		data, "wan: 1 2", "wan: -1 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15",
		"wan: 0 1 2 3 4 5 6 7 ? 9 10 11 12 13 14 15",
	} {
		if _, ok := parseWANBytes(strings.NewReader(input), "wan"); ok {
			t.Fatalf("accepted invalid WAN counters in %q", input)
		}
	}
}

func TestWANRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wan := Interface{Up: true, Device: "eth1", Uptime: 100}
		var current wanBytes
		var step uint64 = 10
		s := wanSampler{read: func(device string) (wanBytes, bool) {
			if device != wan.Device {
				t.Fatalf("sampling %q, want %q", device, wan.Device)
			}
			current.rx += step
			current.tx += 2 * step
			return current, true
		}}
		check := func(download float64, wait time.Duration) {
			t.Helper()
			start := time.Now()
			got := s.rate(t.Context(), wan)
			if got == nil || got.Download != download || got.Upload != download*2 || time.Since(start) != wait {
				t.Fatalf("rate %+v after %v, want %g down and %g up after %v", got, time.Since(start), download, download*2, wait)
			}
		}
		const warmup = 250 * time.Millisecond
		check(40, warmup)
		check(40, 0)
		time.Sleep(5 * time.Second)
		check(2, 0)
		step = 0
		time.Sleep(5 * time.Second)
		check(0, 0)

		// 暂停, 单向计数器回退和重新连接后均使用新基准.
		step = 10
		time.Sleep(time.Minute)
		check(40, warmup)
		time.Sleep(time.Second)
		current.tx = 0
		check(40, warmup)
		wan.Device = "pppoe-wan"
		check(40, warmup)
		wan.Uptime = 1
		check(40, warmup)
		wan.Up = false
		if s.rate(t.Context(), wan) != nil {
			t.Fatal("offline WAN returned a rate")
		}
		wan.Up = true
		check(40, warmup)
	})
}

func TestWANConcurrentSampling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wan := Interface{Up: true, Device: "pppoe-wan"}
		var reads uint64
		s := wanSampler{read: func(string) (wanBytes, bool) {
			reads++
			if reads == 3 {
				time.Sleep(50 * time.Millisecond)
			}
			return wanBytes{rx: reads * 300}, true
		}}
		results := make(chan *WANRate, 2)
		for range cap(results) {
			go func() { results <- s.rate(t.Context(), wan) }()
		}
		// 两个页面共用两次读取.
		for range cap(results) {
			if got := <-results; got == nil || got.Download != 1200 || got.Upload != 0 {
				t.Fatalf("shared rate: %+v", got)
			}
		}
		if reads != 2 {
			t.Fatalf("got %d reads, want 2", reads)
		}
		// 下一轮的采样间隔包含读取花费的 50ms.
		time.Sleep(250 * time.Millisecond)
		if got := s.rate(t.Context(), wan); got == nil || got.Download != 1000 {
			t.Fatalf("delayed rate: %+v", got)
		}
	})
}

func TestWANRateUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wan := Interface{Up: true, Device: "eth1"}
		available := false
		s := wanSampler{read: func(string) (wanBytes, bool) { return wanBytes{}, available }}
		if s.rate(t.Context(), wan) != nil {
			t.Fatal("missing counters returned a rate")
		}
		available = true
		if s.rate(t.Context(), Interface{Up: true}) != nil {
			t.Fatal("missing device returned a rate")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if s.rate(ctx, wan) != nil || ctx.Err() == nil {
			t.Fatal("sampling should stop at the request deadline")
		}
	})
}
