package traffic

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"capybara/internal/openwrt"
)

// 在 SQLite 已提交、原文件尚在时直接结束进程, 验证重新打开数据库后的两条路径.
func TestCompactPowerLoss(t *testing.T) {
	const key = "CAPYBARA_TEST_ARCHIVE_CUT"
	s := retentionFixture(30)
	if path := os.Getenv(key); path != "" {
		db := openArchive(t, path)
		_, err := Compact(t.Context(), s, db, func() error {
			return syscall.Kill(os.Getpid(), syscall.SIGKILL)
		})
		t.Fatal("expected SIGKILL", err)
	}
	path := filepath.Join(t.TempDir(), "data", "history.db")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCompactPowerLoss$")
	cmd.Env = append(os.Environ(), key+"="+path)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL || ctx.Err() != nil {
		t.Fatal(err, string(out))
	}
	db := openArchive(t, path)
	h := &History{Resets: db}
	defer h.Stop()
	day := s.days[0]
	for i := 0; i < 2; i++ {
		h.Invalidate()
		r, err := sampled(t, h, s.historySource, macA)
		if err != nil || r.States[lifetime] != ready || r.Totals[lifetime].Upload != 31 || s.calls[day] != 0 {
			t.Fatal(i, r, err, s.calls)
		}
		if n, err := Compact(ctx, s, db, synced); err != nil || n != 1-i {
			t.Fatal(i, n, err)
		}
	}
}

// 在后台任务取得日期清单和读取旧文件之间完成一次独立归档.
type movedArchive struct {
	*retentionSource
	move func() error
}

func (s *movedArchive) TrafficDay(ctx context.Context, day string) (map[string]openwrt.Traffic, error) {
	if day != "" && s.move != nil {
		move := s.move
		s.move = nil
		if err := move(); err != nil {
			return nil, err
		}
		return nil, os.ErrNotExist
	}
	return s.historySource.TrafficDay(ctx, day)
}

func TestCompactDuringHistoryScan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "history.db")
	reader, writer := openArchive(t, path), openArchive(t, path)
	ctx := t.Context()
	s := &movedArchive{retentionSource: retentionFixture(35)}
	s.move = func() error {
		_, err := Compact(ctx, s.retentionSource, writer, synced)
		return err
	}
	h := &History{Resets: reader}
	defer h.Stop()
	for i := 0; i < 3; i++ {
		r, err := h.Report(ctx, s, macA)
		if err != nil || (r.States[lifetime] == ready && r.Totals[lifetime].Upload != 36) ||
			(i == 2 && r.States[lifetime] != ready) || r.Totals[0].Upload != 1 {
			t.Fatal(i, r, err)
		}
		waitScan(t, h)
	}
	if len(s.removed) != 1 {
		t.Fatal(s.removed)
	}
}

func TestCompactResetAfterTimezoneChange(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "data", "stats.db"))
	s := retentionFixture(0)
	h := &History{Resets: db}
	defer h.Stop()
	ctx := t.Context()
	s.rows[""][macA] = openwrt.Traffic{Upload: 100}
	if _, err := h.Reset(ctx, s, macA); err != nil {
		t.Fatal(err)
	}
	s.rows["2024-03-01"][macA] = openwrt.Traffic{Upload: 105}
	s.rows[""][macA] = openwrt.Traffic{Upload: 1}
	s.now = s.now.AddDate(0, 0, 35).In(time.FixedZone("west", -8*3600))
	for range 2 {
		h.Invalidate()
		r, err := sampled(t, h, s.historySource, macA)
		if err != nil || r.Totals[lifetime].Upload != 6 || r.States[lifetime] != ready {
			t.Fatal(r, err)
		}
		if _, err := Compact(ctx, s, db, synced); err != nil {
			t.Fatal(err)
		}
	}
}
