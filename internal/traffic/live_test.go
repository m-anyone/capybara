package traffic

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 实时查询只读一个设备. 归档走与正式环境相同的全量接口.
type deviceSource struct {
	*historySource
	reads int
	block chan struct{}
}

func (s *deviceSource) TrafficDevice(ctx context.Context, mac string) (openwrt.Traffic, bool, error) {
	s.mu.Lock()
	s.reads++
	row, ok := s.rows[""][mac]
	err := s.err[""]
	s.mu.Unlock()
	if s.block != nil {
		select {
		case <-ctx.Done():
			return openwrt.Traffic{}, false, ctx.Err()
		case <-s.block:
		}
	}
	return row, ok, err
}

func TestLiveSampleSharing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &deviceSource{historySource: fixture(), block: make(chan struct{})}
		h := new(History)
		defer h.Stop()
		var group sync.WaitGroup
		for range 20 {
			group.Go(func() {
				r, err := h.Report(t.Context(), s, macA)
				if err != nil || r.Totals[0].Upload != 1 {
					t.Errorf("report=%v, err=%v", r, err)
				}
			})
		}
		synctest.Wait()
		if s.reads != 1 {
			t.Fatalf("concurrent reads=%d", s.reads)
		}
		canceled, cancel := context.WithCancel(t.Context())
		group.Go(func() {
			if _, err := h.Report(canceled, s, macA); !errors.Is(err, context.Canceled) {
				t.Errorf("cancel: %v", err)
			}
		})
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(s.block)
		group.Wait()
		synctest.Wait()

		check := func(mac string, want uint64, calls int) {
			t.Helper()
			r, err := h.Report(t.Context(), s, mac)
			synctest.Wait()
			if err != nil || r.Totals[0].Upload != want || s.reads != calls || s.calls[""] != 0 {
				t.Fatal(r, err, s.reads, s.calls)
			}
		}
		check(macA, 1, 1)
		check(macB, 0, 2)
		s.rows[""][macA] = openwrt.Traffic{Upload: 20}
		s.now = s.now.Add(time.Second) // 跨 UTC 零点时必须取得新样本.
		check(macA, 20, 3)
		s.now = s.now.Add(time.Second)
		check(macA, 20, 3)
		s.err["daily"] = openwrt.ErrNLBWMismatch
		if _, err := h.Report(t.Context(), s, macA); !errors.Is(err, openwrt.ErrNLBWMismatch) || h.current != nil {
			t.Fatal("configuration changed", err)
		}
		delete(s.err, "daily")
		s.err[""] = openwrt.ErrNLBWStopped
		if _, err := h.Report(t.Context(), s, macA); !errors.Is(err, openwrt.ErrNLBWStopped) {
			t.Fatal("missing fault", err)
		}
		delete(s.err, "")
		check(macA, 20, 5)
	})
}

func TestLiveFirstReaderCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &deviceSource{historySource: fixture(), block: make(chan struct{})}
		h := new(History)
		defer h.Stop()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			if _, err := h.Report(ctx, s, macA); !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		}()
		synctest.Wait()
		go func() {
			if r, err := h.Report(t.Context(), s, macA); err != nil || r.Totals[0].Upload != 1 {
				t.Error(r, err)
			}
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(s.block)
		synctest.Wait()
		if s.reads != 2 {
			t.Fatal("waiting request should retry", s.reads)
		}
	})
}

// 模拟写事务已经可见, 重置请求尚未返回时另一个页面查询同一设备.
type visibleResetStore struct {
	*store.Store
	afterCommit func()
}

func (s *visibleResetStore) SetTrafficReset(ctx context.Context, mac string, reset store.TrafficReset) error {
	if err := s.Store.SetTrafficReset(ctx, mac, reset); err != nil {
		return err
	}
	s.afterCommit()
	return nil
}

func TestLiveResetRequiresFreshSample(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	s := &deviceSource{historySource: fixture()}
	writes := &visibleResetStore{Store: db}
	h := &History{Resets: writes}
	defer h.Stop()
	ctx := t.Context()
	if _, err := h.Report(ctx, s, macA); err != nil {
		t.Fatal(err)
	}
	waitScan(t, h)
	s.rows[""][macA] = openwrt.Traffic{Upload: 45}
	writes.afterCommit = func() {
		s.rows[""][macA] = openwrt.Traffic{Upload: 50}
		if r, err := h.Report(ctx, s, macA); err != nil || r.Totals[0].Upload != 5 {
			t.Fatal("old sample used after reset", r, err)
		}
	}
	if pending, err := h.Reset(ctx, s, macA); err != nil || pending {
		t.Fatal(pending, err)
	}
	if r, err := h.Report(ctx, s, macA); err != nil || r.Totals[0].Upload != 5 || s.reads != 3 {
		t.Fatal(r, s.reads, err)
	}
}

func TestHistoryIdleRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &deviceSource{historySource: fixture()}
		s.days = []string{"2024-02-29"}
		s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Upload: 10}}
		h := new(History)
		defer h.Stop()
		poll := func(mac string) {
			t.Helper()
			if _, err := h.Report(t.Context(), s, mac); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		poll(macA)
		time.Sleep(idleTimeout - time.Second)
		for i := range 96 {
			poll(fmt.Sprintf("02:00:00:00:00:%02x", i))
		}
		time.Sleep(time.Second)
		synctest.Wait()
		h.mu.Lock()
		active := h.cache != nil && len(h.current) <= 64
		h.mu.Unlock()
		if !active || s.calls[s.days[0]] != 1 {
			t.Fatal("active history evicted or unbounded samples")
		}
		time.Sleep(idleTimeout)
		synctest.Wait()
		if h.cache != nil || h.current != nil || h.idle != nil {
			t.Fatal("cache retained while idle")
		}
		poll(macA)
		if s.calls[s.days[0]] != 2 {
			t.Fatal("history not refreshed")
		}
		h.Stop()
		if h.cache != nil || h.idle != nil || h.current != nil {
			t.Fatal("cache retained on stop")
		}
	})
}
