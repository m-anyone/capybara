package traffic

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

type changingCycleSource struct{ *checkpointSource }

func (s changingCycleSource) CommitTraffic(ctx context.Context, day, mac string, baseline openwrt.Traffic) error {
	err := s.checkpointSource.CommitTraffic(ctx, day, mac, baseline)
	s.now = s.now.Add(time.Second)
	return err
}

func TestResetAcrossCycleBoundary(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	// 上海时间 07:59:59 开始重置, 保存完成时已经进入下一统计周期.
	s := changingCycleSource{&checkpointSource{historySource: fixture()}}
	if _, err := h.Reset(ctx, s, macA); !errors.Is(err, ErrResetCheckpoint) {
		t.Fatal(err)
	}
	if got, err := db.TrafficReset(ctx, macA); err != nil || got.At != 0 {
		t.Fatal(got, err)
	}
}

func TestPendingResetCommitsOnce(t *testing.T) {
	ctx := t.Context()
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "traffic.db"))
	h := &History{Resets: db}
	defer h.Stop()
	s := &checkpointSource{historySource: fixture()}
	s.err[""] = openwrt.ErrInvalidTrafficSample
	if pending, err := h.Reset(ctx, s, macA); err != nil || !pending {
		t.Fatal(err)
	}
	delete(s.err, "")
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			r, err := h.Report(ctx, s, macA)
			if err != nil || r.ResetAt == nil || r.Totals[0] != (openwrt.Traffic{}) {
				t.Errorf("report=%+v err=%v", r, err)
			}
		})
	}
	group.Wait()
	if s.commits != 1 {
		t.Fatalf("commits=%d", s.commits)
	}
}
