package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 同名替换物保留权限、字节数和时间. 对原地修改再核对摘要.
func changeUpdateFile(t *testing.T, path string, replace bool) []byte {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		t.Fatal(path, err)
	}
	if replace {
		moveCleanupFile(t, path, path+".old")
	} else {
		data[0] ^= 1
	}
	if err := os.WriteFile(path, data, info.Mode()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, info.Mode()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestUpgradeFileIdentityAcrossRestarts(t *testing.T) {
	for _, role := range []string{"candidate", "snapshot", "receipt", "in-place", "missing"} {
		t.Run(role, func(t *testing.T) {
			db, tx := recoveryFixture(t, downloadPrefix+"62")
			if err := tx.mark(); err != nil {
				t.Fatal(err)
			}
			first := scanRecovery(t, db, tx.target, true, false)
			path := tx.executable
			switch role {
			case "snapshot":
				path = tx.snapshot
			case "receipt":
				path = tx.receipt.path
			}
			var data []byte
			if role == "missing" {
				moveCleanupFile(t, path, path+".old")
			} else {
				data = changeUpdateFile(t, path, role != "in-place")
			}
			if !errors.Is(tx.Activate(), ErrVerification) || tx.executable == "" {
				t.Fatal("activated changed file")
			}
			// 交接中、首次检查后和多次重新启动都必须拒绝同一处冲突.
			if err := first.Finish(nil); !errors.Is(err, ErrCleanupConflict) {
				t.Fatal("initial cleanup", err)
			}
			for range 2 {
				r, err := recoverAt(db, tx.target)
				if err != nil || r.Resumed || !errors.Is(r.Finish(nil), ErrCleanupConflict) {
					t.Fatalf("lost conflict on restart: %+v %v", r, err)
				}
				checkTrialFile(t, db, "latest settings")
				checkTrialFile(t, tx.target, "installed")
				checkTrialFile(t, tx.snapshot, "old snapshot")
				if role != "missing" {
					checkTrialFile(t, path, string(data))
				}
			}
			if role != "in-place" {
				moveCleanupFile(t, path+".old", path)
				if err := scanRecovery(t, db, tx.target, true, false).Finish(nil); err != nil {
					t.Fatal(err)
				}
				if !absent(tx.receipt.path) || !absent(tx.snapshot) || !absent(tx.executable) {
					t.Fatal("missed original after review")
				}
			}
		})
	}
}

func TestDiscardReplacedDownload(t *testing.T) {
	p, release, _ := spaceFixture(t)
	if err := p.stage(t.Context(), release, nil); err != nil {
		t.Fatal(err)
	}
	path := p.staged
	data := changeUpdateFile(t, path, true)
	if err := p.verify(t.Context(), release); !errors.Is(err, ErrVerification) {
		t.Fatal(err)
	}
	if err := p.Discard(); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal("discard", err)
	}
	if _, err := p.Latest(t.Context()); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal("check", err)
	}
	if err := scanRecovery(t, p.database, p.path, false, false).Finish(nil); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal("restart", err)
	}
	checkTrialFile(t, path, string(data))
	moveCleanupFile(t, path+".old", path)
	if err := p.Discard(); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadInterruptedBeforeAndAfterChmod(t *testing.T) {
	for _, mode := range []os.FileMode{0600, 0755} {
		p, r, _ := spaceFixture(t)
		if err := p.stage(t.Context(), r, nil); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p.staged, mode); err != nil {
			t.Fatal(err)
		}
		path, record := p.staged, p.files.receipt.path
		p.staged = ""
		if err := scanRecovery(t, p.database, p.path, false, false).Finish(nil); err != nil || !absent(path) || !absent(record) {
			t.Fatal("stale download", mode, err)
		}
	}
}

func TestInterruptedDownloadUsesOriginalIdentity(t *testing.T) {
	p, _, _ := spaceFixture(t)
	file, err := os.CreateTemp(filepath.Dir(p.path), downloadPrefix+"*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	candidate, err := trackOpen(file, "")
	if err != nil {
		t.Fatal(err)
	}
	files := cleanupPair{candidate: candidate}
	if err := files.save(p.database + filepath.Base(file.Name()) + ownerSuffix); err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("partial"); err != nil {
		t.Fatal(err)
	}
	changeUpdateFile(t, file.Name(), true)
	if err := scanRecovery(t, p.database, p.path, false, false).Finish(nil); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal(err)
	}
	checkTrialFile(t, file.Name(), "partial")
	moveCleanupFile(t, file.Name()+".old", file.Name())
	if err := scanRecovery(t, p.database, p.path, false, false).Finish(nil); err != nil || !absent(file.Name()) {
		t.Fatal("missed interrupted download", err)
	}
}

func TestInterruptedSnapshotUsesOriginalIdentity(t *testing.T) {
	p, r, _ := spaceFixture(t)
	if err := p.stage(t.Context(), r, nil); err != nil {
		t.Fatal(err)
	}
	tx := trial(p.staged, p.path, p.database)
	tx.cleanupPair = p.files
	p.staged = ""
	err := tx.createSnapshot(t.Context(), func(_ context.Context, f *os.File) error {
		if _, err := f.WriteString("partial data"); err != nil {
			t.Fatal(err)
		}
		return context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	changeUpdateFile(t, tx.snapshot, true)
	if err := scanRecovery(t, p.database, p.path, false, false).Finish(nil); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal(err)
	}
	checkTrialFile(t, tx.snapshot, "partial data")
	moveCleanupFile(t, tx.snapshot+".old", tx.snapshot)
	if err := scanRecovery(t, p.database, p.path, true, false).Finish(nil); err != nil {
		t.Fatal(err)
	}
	if !absent(tx.snapshot) || !absent(tx.executable) || !absent(tx.receipt.path) {
		t.Fatal("partial files retained")
	}
}

func TestRecoveryAfterSuccessfulSwitchProtectsNewFiles(t *testing.T) {
	db, tx := recoveryFixture(t, downloadPrefix+"32")
	if err := tx.mark(); err != nil {
		t.Fatal(err)
	}
	name := tx.executable
	if err := tx.Activate(); err != nil {
		t.Fatal(err)
	}
	changeUpdateFile(t, tx.snapshot, true)
	if err := tx.cleanup(); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal(err)
	}
	if err := scanRecovery(t, db, tx.target, false, false).Finish(nil); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal(err)
	}
	moveCleanupFile(t, tx.snapshot+".old", tx.snapshot)
	if err := scanRecovery(t, db, tx.target, false, true).Finish(nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{name, tx.snapshot, db + filepath.Base(name)} {
		trialFile(t, path, "keep")
	}
	if err := scanRecovery(t, db, tx.target, false, false).Finish(nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{name, tx.snapshot, db + filepath.Base(name)} {
		checkTrialFile(t, path, "keep")
	}
}
