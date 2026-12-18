package reboot

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"capybara/internal/store"
)

type fakeDevice struct {
	now                 time.Time
	clockErr, rebootErr error
	reads, calls        int
}

func (d *fakeDevice) LocalTime(context.Context) (time.Time, error) {
	d.reads++
	return d.now, d.clockErr
}

func (d *fakeDevice) Reboot(context.Context) error {
	d.calls++
	return d.rebootErr
}

func TestSchedule(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "data", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	// 使用模拟设备和未来的本地日期, 不依赖测试机时区.
	local := time.Now().In(time.FixedZone("UTC+8", 8*3600)).AddDate(0, 0, 2)
	at := time.Date(local.Year(), local.Month(), local.Day(), 1, 23, 0, 0, local.Location())
	d := &fakeDevice{now: at}
	if err := check(ctx, db, d); err != nil || d.reads != 0 {
		t.Fatal("disabled schedule", err)
	}
	plan := store.RebootPlan{Enabled: true, Time: "01:23", Days: []int{(int(at.Weekday())+6)%7 + 1}}
	if err := db.SetRebootPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	d.clockErr = errors.New("clock unavailable")
	if err := check(ctx, db, d); !errors.Is(err, d.clockErr) || d.calls != 0 {
		t.Fatal("clock failure", err)
	}
	d.clockErr = nil
	for _, offset := range []time.Duration{-24 * time.Hour, -time.Minute, 0, time.Second, time.Minute} {
		d.now = at.Add(offset)
		if err := check(ctx, db, d); err != nil {
			t.Fatal(err)
		}
		want := 0
		if offset >= 0 {
			want = 1
		}
		if d.calls != want {
			t.Fatalf("at %v: %d calls", offset, d.calls)
		}
	}
	d.now = at.AddDate(0, 0, 7)
	d.rebootErr = errors.New("simulated failure")
	if err := check(ctx, db, d); !errors.Is(err, d.rebootErr) || d.calls != 2 {
		t.Fatal("reboot failure", err)
	}
	if err := check(ctx, db, d); err != nil || d.calls != 2 {
		t.Fatal("repeated failure", err)
	}
}

func TestStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan struct{})
	go func() { Run(ctx, nil, &fakeDevice{}, &sync.Mutex{}); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("scheduler still active")
	}
}
