package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func moveCleanupFile(t *testing.T, old, next string) {
	t.Helper()
	if err := os.Rename(old, next); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryRetryRemainingOnly(t *testing.T) {
	db, tx := recoveryFixture(t, downloadPrefix+"10")
	dir, bin := filepath.Dir(db), filepath.Dir(tx.target)
	done, changed := filepath.Join(bin, downloadPrefix+"11"), filepath.Join(bin, downloadPrefix+"12")
	trialFile(t, done, "old")
	trialFile(t, changed, "old")
	for _, path := range []string{done, changed} {
		registerUpdate(t, db, trial(path, tx.target, db))
	}
	r := scanRecovery(t, db, tx.target, true, false)
	// 临时失去快照目录的同时, 一份独立下载已被换成同名文件.
	moveCleanupFile(t, dir, dir+".offline")
	moveCleanupFile(t, changed, changed+".saved")
	trialFile(t, changed, "new")
	if err := r.Finish(nil); err == nil || errors.Is(err, ErrCleanupConflict) || len(r.pending) != 3 {
		t.Fatalf("temporary failure lost: %v, remaining=%d", err, len(r.pending))
	}
	checkTrialFile(t, done, "old")
	checkTrialFile(t, tx.executable, "candidate")
	checkTrialFile(t, changed, "new")

	// 下一次只重试未完成项. 已清理的名称被新下载复用, 同时还有全新的下载.
	moveCleanupFile(t, dir+".offline", dir)
	fresh := filepath.Join(bin, downloadPrefix+"13")
	trialFile(t, fresh, "fresh download")
	if err := r.Finish(nil); !errors.Is(err, ErrCleanupConflict) || len(r.pending) != 1 {
		t.Fatalf("expected only conflict: %v, remaining=%d", err, len(r.pending))
	}
	if !absent(done) || !absent(tx.executable) || !absent(tx.snapshot) {
		t.Fatal("missed retry of original pair")
	}
	trialFile(t, done, "new download")
	checkTrialFile(t, changed, "new")
	moveCleanupFile(t, changed+".saved", changed)
	if err := r.Finish(nil); err != nil || len(r.pending) != 0 || !absent(changed) {
		t.Fatal("failed to clean original after confirmation", err)
	}
	checkTrialFile(t, db, "latest settings")
	checkTrialFile(t, tx.target, "installed")
	checkTrialFile(t, done, "new download")
	checkTrialFile(t, fresh, "fresh download")
}

func TestRecoveryRetryPairIdentity(t *testing.T) {
	for _, role := range []string{"marker", "candidate", "in-place"} {
		t.Run(role, func(t *testing.T) {
			db, tx := recoveryFixture(t, downloadPrefix+"42")
			r := scanRecovery(t, db, tx.target, true, false)
			path := tx.snapshot
			if role == "candidate" {
				path = tx.executable
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			// 替换时保留长度、权限、时间以单独验证文件身份. 原地改写只改变内容和修改时间.
			when := info.ModTime()
			if role == "in-place" {
				when = when.Add(time.Minute)
			} else {
				moveCleanupFile(t, path, path+".saved")
			}
			data := make([]byte, info.Size())
			if err := os.WriteFile(path, data, info.Mode()); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, info.Mode()); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, when, when); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := r.Finish(nil); !errors.Is(err, ErrCleanupConflict) {
					t.Fatal("expected conflict", err)
				}
				if absent(tx.snapshot) || absent(tx.executable) {
					t.Fatal("partially removed changed pair")
				}
			}
		})
	}
}

func TestRecoveryRetryTrial(t *testing.T) {
	db, tx := recoveryFixture(t, downloadPrefix+"77")
	if err := tx.mark(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Activate(); err != nil {
		t.Fatal(err)
	}
	var r *Recovery
	moveCleanupFile(t, tx.snapshot, tx.snapshot+".saved")
	trialFile(t, tx.snapshot, "new marker")
	if err := r.Finish(tx); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal("accepted replacement", err)
	}
	checkTrialFile(t, tx.snapshot, "new marker")
	moveCleanupFile(t, tx.snapshot+".saved", tx.snapshot)
	if err := r.Finish(tx); err != nil || !absent(tx.snapshot) {
		t.Fatal("trial retry failed", err)
	}
	trialFile(t, tx.snapshot, "reused name")
	if err := r.Finish(tx); err != nil {
		t.Fatal(err)
	}
	checkTrialFile(t, tx.snapshot, "reused name")
	checkTrialFile(t, db, "latest settings")
	checkTrialFile(t, tx.target, "candidate")
}

func TestCleanupAfterManualReview(t *testing.T) {
	db, tx := recoveryFixture(t, downloadPrefix+"43")
	r := scanRecovery(t, db, tx.target, true, false)
	moveCleanupFile(t, tx.receipt.path, tx.receipt.path+".saved")
	if !errors.Is(r.Finish(nil), ErrCleanupConflict) {
		t.Fatal("accepted missing receipt")
	}
	for _, path := range []string{tx.executable, tx.snapshot} {
		moveCleanupFile(t, path, path+".saved")
	}
	if err := r.Finish(nil); err != nil || len(r.pending) != 0 {
		t.Fatal("manual cleanup still pending", err)
	}
	checkTrialFile(t, tx.executable+".saved", "candidate")
	checkTrialFile(t, tx.snapshot+".saved", "old snapshot")
}
