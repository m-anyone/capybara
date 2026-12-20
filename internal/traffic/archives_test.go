package traffic

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

// 使用固定的系统周期验证各档边界. 未列出的日期、其他周期和当前值相互独立.
func TestArchiveFailuresByWindow(t *testing.T) {
	for age, first := range map[int]int{1: 1, 2: 1, 3: 2, 6: 2, 7: 3, 29: 3, 30: 4, 40: 4} {
		s := fixture()
		start := s.now.UTC().Truncate(24 * time.Hour)
		bad := start.AddDate(0, 0, -age).Format(time.DateOnly)
		s.days = []string{bad, bad}
		s.err[bad] = errors.New("bad day")
		h := new(History)
		r, err := sampled(t, h, s, macA)
		if err != nil || s.calls[bad] != 1 {
			t.Fatalf("age %d: %v, reads=%v", age, err, s.calls)
		}
		for i, state := range r.States {
			if (i < first && (state != ready || r.Totals[i].Upload != 1)) ||
				(i >= first && (state != incomplete || r.Totals[i] != (openwrt.Traffic{}))) {
				t.Fatalf("age %d: %+v", age, r)
			}
		}
	}
}

func TestRetryArchives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := fixture()
		s.days = []string{"2024-01-01", "2024-02-29", "2024-02-22"}
		for _, day := range s.days {
			s.rows[day] = map[string]openwrt.Traffic{macA: {Upload: 10}}
		}
		for _, day := range []string{s.days[0], s.days[2]} {
			s.err[day] = errors.New("sensitive")
		}
		h := new(History)
		var out bytes.Buffer
		ctx := diagnostics.NewRequest(diagnostics.New(&out, &out).Context(t.Context()))
		poll := func() Report {
			t.Helper()
			r, err := h.Report(ctx, s, macA)
			if err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			return r
		}
		if r := poll(); r.States[4] != loading || r.States[0] != ready {
			t.Fatal(r)
		}
		if r := poll(); r.States[3] != incomplete || r.Totals[2].Upload != 11 {
			t.Fatal(r)
		}
		time.Sleep(retryInterval - time.Second)
		poll()
		if s.calls[s.days[0]] != 1 {
			t.Fatal("unexpected early retry")
		}
		delete(s.err, s.days[2])
		time.Sleep(time.Second)
		if r := poll(); r.States[3] != incomplete {
			t.Fatal("retry must preserve incomplete state")
		}
		if r := poll(); r.States[4] != incomplete || r.Totals[3].Upload != 21 {
			t.Fatal(r)
		}
		delete(s.err, s.days[0])
		time.Sleep(retryInterval)
		poll()
		if r := poll(); r.States[4] != ready || r.Totals[4].Upload != 31 || s.calls[s.days[1]] != 1 || s.calls[s.days[2]] != 2 || s.calls[s.days[0]] != 3 {
			t.Fatal(r, s.calls)
		}
		logs := out.String()
		if strings.Count(logs, "traffic.archive") != 2 || !strings.Contains(logs, "archive_day") || !strings.Contains(logs, "recovered") ||
			!strings.Contains(logs, diagnostics.RequestID(ctx)) || strings.Contains(logs, "sensitive") || strings.Contains(logs, macA) {
			t.Fatal(logs)
		}
	})
}

func TestArchiveListFailure(t *testing.T) {
	s := fixture()
	s.err["days"] = errors.New("damaged list")
	h := new(History)
	r, err := sampled(t, h, s, macA)
	if err != nil || r.States != [5]string{ready, incomplete, incomplete, incomplete, incomplete} || r.Totals[0].Download != 2 {
		t.Fatal(r, err)
	}
	delete(s.err, "days")
	h.cache.nextTry = time.Now()
	r, err = sampled(t, h, s, macA)
	if err != nil || r.States[4] != ready || r.Totals[4].Upload != 1 {
		t.Fatal(r, err)
	}
}

func TestArchiveBatch(t *testing.T) {
	s := fixture()
	start := s.now.UTC().Truncate(24 * time.Hour)
	for i := batchSize + 1; i >= 1; i-- {
		day := start.AddDate(0, 0, -i).Format(time.DateOnly)
		s.days = append(s.days, day)
		s.rows[day] = map[string]openwrt.Traffic{macA: {Upload: 1}}
	}
	h := new(History)
	r, err := sampled(t, h, s, macA)
	if err != nil || r.States[4] != loading || r.Totals[3].Upload != 30 {
		t.Fatal(r, err)
	}
	waitScan(t, h)
	r, err = h.Report(t.Context(), s, macA)
	if err != nil || r.Totals[4].Upload != batchSize+2 || s.calls[s.days[0]] != 1 {
		t.Fatal(r, err)
	}
}

type waitingSource struct {
	*historySource
	started chan struct{}
}

func (s waitingSource) TrafficFiles(ctx context.Context) (openwrt.TrafficFiles, error) {
	close(s.started)
	<-ctx.Done()
	return openwrt.TrafficFiles{}, ctx.Err()
}

func TestCancelArchiveJob(t *testing.T) {
	for _, stop := range []bool{true, false} {
		s := waitingSource{fixture(), make(chan struct{})}
		h := new(History)
		if _, err := h.Report(t.Context(), s, macA); err != nil {
			t.Fatal(err)
		}
		<-s.started
		if stop {
			h.Stop()
		} else {
			h.Invalidate()
			waitScan(t, h)
			if r, err := sampled(t, h, s.historySource, macA); err != nil || r.States[4] != ready {
				t.Fatal(r, err)
			}
		}
	}
}
