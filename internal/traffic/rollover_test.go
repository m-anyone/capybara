package traffic

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func TestLiveRolloverSharedRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := new(History)
		defer h.Stop()
		s := &deviceSource{historySource: fixture(), block: make(chan struct{})}
		start := s.now.Add(time.Second)
		var group sync.WaitGroup
		for range 8 {
			group.Go(func() {
				r, err := h.Report(t.Context(), s, macA)
				if err != nil || !r.Start.Equal(start) || r.Totals[0].Upload != 7 {
					t.Errorf("report=%+v, err=%v", r, err)
				}
			})
		}
		synctest.Wait()
		// 多个查询等待同一份旧读数时换日, 只需共享一次新的读取.
		s.now = start
		s.rows[""][macA] = openwrt.Traffic{Upload: 7}
		close(s.block)
		group.Wait()
		if s.reads != 2 {
			t.Fatalf("reads=%d, want 2", s.reads)
		}
	})
}

// 全量读取接口也可能在命令执行期间遇到系统校时.
type clockChangeSource struct {
	*historySource
	afterRead func()
}

func (s *clockChangeSource) TrafficDay(ctx context.Context, day string) (map[string]openwrt.Traffic, error) {
	rows, err := s.historySource.TrafficDay(ctx, day)
	if day == "" {
		s.afterRead()
	}
	return rows, err
}

func TestSampleClockFailurePreservesReset(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := &clockChangeSource{historySource: fixture()}
	old := store.TrafficReset{At: s.now.Unix(), Day: "2024-03-01", Upload: 50}
	if err := db.SetTrafficReset(ctx, macA, old); err != nil {
		t.Fatal(err)
	}
	timeErr := errors.New("clock unavailable")
	s.afterRead = func() { s.err["time"] = timeErr }
	if _, err := h.Report(ctx, s, macA); !errors.Is(err, timeErr) || s.calls[""] != 1 {
		t.Fatal(err, s.calls)
	}
	delete(s.err, "time")
	s.afterRead = func() { s.now = s.now.Add(24 * time.Hour) }
	if _, err := h.Reset(ctx, s, macA); !errors.Is(err, errCycleChanged) || s.calls[""] != 3 {
		t.Fatal(err, s.calls)
	}
	if got, err := db.TrafficReset(ctx, macA); err != nil || got != old {
		t.Fatal("changed reset", got, err)
	}
}

func TestResetRetriesWhenArchiveDateChanges(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := &clockChangeSource{historySource: fixture()}
	// UTC 周期相同, 切换到西八区后归档日期由 3 月 1 日变为 2 月 29 日.
	s.err[""] = openwrt.ErrInvalidTrafficSample
	s.afterRead = func() {
		s.now = s.now.In(time.FixedZone("west", -8*3600))
		delete(s.err, "")
	}
	if pending, err := h.Reset(ctx, s, macA); err != nil || pending || s.calls[""] != 2 {
		t.Fatal(pending, err, s.calls)
	}
	got, err := db.TrafficReset(ctx, macA)
	if err != nil || got.Day != "2024-02-29" || got.Upload != 1 || got.Download != 2 {
		t.Fatal(got, err)
	}
}
