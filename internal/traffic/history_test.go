package traffic

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

const (
	macA = "02:00:00:00:00:01"
	macB = "02:00:00:00:00:02"
)

type historySource struct {
	now   time.Time
	daily bool
	days  []string
	rows  map[string]map[string]openwrt.Traffic
	err   map[string]error
	mu    sync.Mutex
	calls map[string]int
}

func fixture() *historySource {
	return &historySource{
		now:   time.Date(2024, 3, 2, 7, 59, 59, 0, time.FixedZone("CST", 8*3600)),
		daily: true,
		rows:  map[string]map[string]openwrt.Traffic{"": {macA: {Upload: 1, Download: 2}}},
		err:   map[string]error{},
		calls: map[string]int{},
	}
}

func (s *historySource) TrafficDaily(context.Context) (bool, error) {
	return s.daily, s.err["daily"]
}
func (s *historySource) LocalTime(context.Context) (time.Time, error) {
	return s.now, s.err["time"]
}
func (s *historySource) TrafficDays(context.Context) ([]string, error) {
	return s.days, s.err["days"]
}
func (s *historySource) TrafficDay(_ context.Context, day string) (map[string]openwrt.Traffic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[day]++
	return s.rows[day], s.err[day]
}

func TestHistoryPeriods(t *testing.T) {
	s := fixture()
	// 路由器当地 07:59:59 仍在前一天 08:00 开始的周期, 跨越闰日.
	current := time.Date(2024, 3, 1, 8, 0, 0, 0, s.now.Location())
	for i, age := range []int{1, 2, 3, 6, 7, 29, 30, 365} {
		day := current.AddDate(0, 0, -age).Format(time.DateOnly)
		s.days = append(s.days, day)
		value := uint64(2 << i)
		s.rows[day] = map[string]openwrt.Traffic{macA: {Upload: value, Download: value * 2}, macB: {Upload: 100}}
	}
	s.days = append(s.days, "2024-02-29", "2024-03-01", "2024-03-02", "bad")
	h := new(History)
	report, err := h.Report(t.Context(), s, macA)
	if err != nil || report.MAC != macA || report.Start.Format(time.RFC3339) != "2024-03-01T08:00:00+08:00" {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	for i, want := range []uint64{1, 7, 31, 127, 511} {
		if report.Totals[i] != (openwrt.Traffic{Upload: want, Download: 2 * want}) {
			t.Errorf("period %d=%+v", i, report.Totals[i])
		}
	}
	if len(s.calls) != 9 || s.calls["2024-02-29"] != 1 {
		t.Fatalf("reads=%v", s.calls)
	}
	second, err := h.Report(t.Context(), s, macB)
	if err != nil || second.Totals[0].Upload != 0 || second.Totals[4].Upload != 800 || s.calls["2024-02-29"] != 1 {
		t.Fatalf("second report=%+v err=%v", second, err)
	}
}

func TestHistoryCache(t *testing.T) {
	s := fixture()
	s.days = []string{"2024-02-29", "2024-03-01"}
	s.rows["2024-02-29"] = map[string]openwrt.Traffic{macA: {Upload: 10}}
	s.rows["2024-03-01"] = map[string]openwrt.Traffic{macA: {Upload: 20}}
	h := new(History)
	check := func(want uint64, reads int) {
		t.Helper()
		report, err := h.Report(t.Context(), s, macA)
		if err != nil || report.Totals[4].Upload != want || s.calls["2024-02-29"] != reads {
			t.Fatalf("report=%+v reads=%v err=%v", report, s.calls, err)
		}
	}
	check(11, 1)
	s.rows[""][macA] = openwrt.Traffic{Upload: 5}
	check(15, 1)
	s.now = s.now.Add(time.Second)
	check(35, 2)
	s.now = s.now.In(time.FixedZone("west", -7*3600))
	check(15, 3)
	h.loaded = time.Now().Add(-6 * time.Minute)
	s.rows["2024-02-29"][macA] = openwrt.Traffic{Upload: 11}
	check(16, 4)
}

func TestHistoryConcurrent(t *testing.T) {
	s := fixture()
	s.days = []string{"2024-02-28"}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Upload: 10}}
	h := new(History)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			report, err := h.Report(t.Context(), s, macA)
			if err != nil || report.Totals[4].Upload != 11 {
				t.Errorf("report=%+v err=%v", report, err)
			}
		})
	}
	wg.Wait()
	if s.calls[""] != 20 || s.calls[s.days[0]] != 1 {
		t.Fatalf("reads=%v", s.calls)
	}
	// 模拟其它请求正在刷新缓存.
	h.gate <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := h.Report(ctx, s, macA); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	<-h.gate
}

func TestHistoryErrors(t *testing.T) {
	s := fixture()
	h := new(History)
	s.daily = false
	if _, err := h.Report(t.Context(), s, macA); !errors.Is(err, ErrNotDaily) || len(s.calls) != 0 {
		t.Fatalf("daily: %v", err)
	}
	s.daily = true
	s.days = []string{"2024-02-27", "2024-02-28"}
	want := errors.New("read failed")
	for _, key := range []string{"daily", "time", "", "days", "2024-02-28"} {
		s.err[key] = want
		if _, err := h.Report(t.Context(), s, macA); !errors.Is(err, want) {
			t.Fatalf("read %q: %v", key, err)
		}
		delete(s.err, key)
	}
	if _, err := h.Report(t.Context(), s, macA); err != nil || s.calls["2024-02-27"] != 2 {
		t.Fatalf("retry: %v, calls=%v", err, s.calls)
	}
}

func TestHistoryOverflow(t *testing.T) {
	s := fixture()
	s.days = []string{"2024-02-29", "2024-02-28"}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Download: math.MaxUint64}}
	h := new(History)
	if _, err := h.Report(t.Context(), s, macA); err == nil {
		t.Fatal("live data overflow")
	}
	s.rows[s.days[1]] = map[string]openwrt.Traffic{macA: {Download: 1}}
	if _, err := new(History).Report(t.Context(), s, macA); err == nil {
		t.Fatal("archive overflow")
	}
}

func TestHistoryInvalidate(t *testing.T) {
	s := fixture()
	s.days = []string{"2024-02-29"}
	h := new(History)
	report, err := h.Report(t.Context(), s, macA)
	if err != nil || report.Totals[4].Upload != 1 {
		t.Fatalf("initial: %+v, %v", report, err)
	}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Upload: 10}}
	h.Invalidate()
	report, err = h.Report(t.Context(), s, macA)
	if err != nil || report.Totals[4].Upload != 11 {
		t.Fatalf("after invalidate: %+v, %v", report, err)
	}
}
