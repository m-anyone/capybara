package traffic

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

func TestResetAcrossDays(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "data", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := fixture()
	s.rows[""] = map[string]openwrt.Traffic{macA: {Upload: 50, Download: 100}, macB: {Upload: 25}}
	s.days = []string{"2024-02-28", "2024-02-29"}
	s.rows[s.days[0]] = map[string]openwrt.Traffic{macA: {Upload: 999}, macB: {Upload: 10}}
	s.err[s.days[1]] = errors.New("old archive failed")
	h := &History{Resets: db}
	defer h.Stop()
	if r, err := sampled(t, h, s, macA); err != nil || r.States[1] != incomplete {
		t.Fatal(r, err)
	}
	if _, err := h.Reset(t.Context(), s, macA); err != nil {
		t.Fatal(err)
	}
	resetAt := s.now
	s.rows[""][macA] = openwrt.Traffic{Upload: 55, Download: 110}
	check := func(want [5]uint64) {
		t.Helper()
		r, err := sampled(t, h, s, macA)
		if err != nil || r.ResetAt == nil || !r.ResetAt.Equal(resetAt) {
			t.Fatal(r, err)
		}
		for i, up := range want {
			if r.States[i] != ready || r.Totals[i].Upload != up || r.Totals[i].Download != up*2 {
				t.Fatal(r, want)
			}
		}
	}
	check([5]uint64{5, 5, 5, 5, 5})
	// 08:00 换日. 重置当天的已用字节只扣一次. 重置前的损坏日期仍影响另一台设备.
	s.now = s.now.Add(time.Second)
	s.days = append(s.days, "2024-03-01")
	s.rows["2024-03-01"] = s.rows[""]
	s.rows[""] = map[string]openwrt.Traffic{macA: {Upload: 7, Download: 14}, macB: {Upload: 9}}
	check([5]uint64{7, 12, 12, 12, 12})
	if other, err := sampled(t, h, s, macB); err != nil || other.ResetAt != nil || other.Totals[0].Upload != 9 || other.States[1] != incomplete {
		t.Fatal(other, err)
	}
	delete(s.err, "2024-02-29")
	s.days = append(s.days, "2024-03-02")
	s.rows["2024-03-02"] = s.rows[""]
	s.now = s.now.AddDate(0, 0, 2)
	s.rows[""] = map[string]openwrt.Traffic{macA: {Upload: 2, Download: 4}}
	check([5]uint64{2, 9, 14, 14, 14})
	if other, err := sampled(t, h, s, macB); err != nil || other.Totals[4].Upload != 44 {
		t.Fatal(other, err)
	}
	// 重置之后的新故障仍按所属统计窗口提示.
	s.err["2024-03-02"] = errors.New("recent archive failed")
	h.Invalidate()
	if r, err := sampled(t, h, s, macA); err != nil || r.States[1] != incomplete || r.States[0] != ready {
		t.Fatal(r, err)
	}
}

func TestResetWithoutArchiveList(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "data", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := fixture()
	h := &History{Resets: db}
	s.err["days"] = errors.New("archive directory failed")
	if _, err := h.Reset(t.Context(), s, macA); err != nil {
		t.Fatal(err)
	}
	r, err := h.Report(t.Context(), s, macA)
	if err != nil || r.States[4] != ready || r.Totals[4] != (openwrt.Traffic{}) || h.cache != nil {
		t.Fatal(r, err)
	}
}
