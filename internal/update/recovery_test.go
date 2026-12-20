package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func registerUpdate(t *testing.T, db string, tx *Trial) {
	t.Helper()
	register := func(path string) cleanupFile {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		file, err := trackOpen(f, digestOf(data))
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	tx.candidate = register(tx.executable)
	info, err := os.Lstat(tx.target)
	if err != nil {
		t.Fatal(err)
	}
	tx.original = cleanupFile{tx.target, identify(info)}
	if !absent(tx.snapshot) {
		tx.marker = register(tx.snapshot)
	}
	if err := tx.save(db + filepath.Base(tx.executable) + ownerSuffix); err != nil {
		t.Fatal(err)
	}
}

func recoveryFixture(t *testing.T, name string) (string, *Trial) {
	t.Helper()
	bin := t.TempDir()
	db := filepath.Join(t.TempDir(), "service.db")
	tx := trial(filepath.Join(bin, name), filepath.Join(bin, "capybara"), db)
	trialFile(t, db, "latest settings")
	trialFile(t, tx.snapshot, "old snapshot")
	trialFile(t, tx.target, "installed")
	trialFile(t, tx.executable, "candidate")
	for _, path := range []string{tx.target, tx.executable} {
		if err := os.Chmod(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	registerUpdate(t, db, tx)
	return db, tx
}

func scanRecovery(t *testing.T, db, target string, reverted, resumed bool) *Recovery {
	t.Helper()
	r, err := recoverAt(db, target)
	if err != nil || r.Reverted != reverted || r.Resumed != resumed {
		t.Fatalf("recovery: %+v, %v, want reverted=%t resumed=%t", r, err, reverted, resumed)
	}
	return r
}

func TestRecoveryAcrossInterruptions(t *testing.T) {
	for _, tc := range []struct {
		phase, name    string
		mark, activate bool
	}{
		{"snapshot", downloadPrefix + "0", false, false},
		{"pending", downloadPrefix + "42", true, false},
		{"activated", downloadPrefix + "4294967295", true, true},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			db, tx := recoveryFixture(t, tc.name)
			staged, original := tx.executable, tx.snapshot
			if tc.mark {
				if err := tx.mark(); err != nil {
					t.Fatal(err)
				}
				if tx.snapshot != original+pendingSuffix || !absent(original) {
					t.Fatal("snapshot marker missing")
				}
			}
			want := "installed"
			if tc.activate {
				if err := tx.Activate(); err != nil {
					t.Fatal(err)
				}
				want = "candidate"
			}

			// 先模拟两次启动在提交前中断, 每次都应能重新识别同一阶段.
			var r *Recovery
			for range 2 {
				r = scanRecovery(t, db, tx.target, !tc.activate, tc.activate)
				checkTrialFile(t, db, "latest settings")
				checkTrialFile(t, tx.target, want)
				checkTrialFile(t, tx.snapshot, "old snapshot")
				if !tc.activate {
					checkTrialFile(t, staged, "candidate")
				}
			}
			for range 2 {
				if err := r.Finish(nil); err != nil {
					t.Fatal(err)
				}
			}
			if !absent(tx.snapshot) || !absent(staged) {
				t.Fatal("completed update retained temporary files")
			}
			scanRecovery(t, db, tx.target, false, false)
			checkTrialFile(t, tx.target, want)
			checkTrialFile(t, db, "latest settings")
		})
	}
}

func TestRecoveryKeepsUnverifiedPair(t *testing.T) {
	db, tx := recoveryFixture(t, downloadPrefix+"541")
	if err := tx.mark(); err != nil {
		t.Fatal(err)
	}
	// 已配对的候选文件权限异常时, 保留完整现场供再次检查.
	if err := os.Chmod(tx.executable, 0600); err != nil {
		t.Fatal(err)
	}
	if err := scanRecovery(t, db, tx.target, false, false).Finish(nil); !errors.Is(err, ErrCleanupConflict) {
		t.Fatal(err)
	}
	checkTrialFile(t, tx.executable, "candidate")
	checkTrialFile(t, tx.snapshot, "old snapshot")
	scanRecovery(t, db, tx.target, false, false)
}

func TestRecoveryFinishTrial(t *testing.T) {
	db, tx := recoveryFixture(t, downloadPrefix+"526")
	extra := filepath.Join(filepath.Dir(tx.target), downloadPrefix+"724")
	trialFile(t, extra, "unrelated")
	if err := tx.mark(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Activate(); err != nil {
		t.Fatal(err)
	}
	// 试运行直接成功时, 只清理这一次交接所用的快照.
	var r *Recovery
	for range 2 {
		if err := r.Finish(tx); err != nil {
			t.Fatal(err)
		}
	}
	if !absent(tx.snapshot) {
		t.Fatal("pending marker retained after activation")
	}
	checkTrialFile(t, tx.target, "candidate")
	checkTrialFile(t, db, "latest settings")
	checkTrialFile(t, extra, "unrelated")
}

func TestRecoveryRetriesCleanup(t *testing.T) {
	db, tx := recoveryFixture(t, downloadPrefix+"123")
	pending := tx.snapshot + pendingSuffix
	trialFile(t, pending, "existing")
	if tx.mark() == nil {
		t.Fatal("overwrote an existing marker")
	}
	checkTrialFile(t, pending, "existing")
	checkTrialFile(t, tx.snapshot, "old snapshot")
	if err := os.Rename(pending, pending+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := tx.mark(); err != nil {
		t.Fatal(err)
	}
	r := scanRecovery(t, db, tx.target, true, false)
	// 扫描后标记被换成链接. 清理应先重新检查标记, 保留判断切换进度所需的候选文件.
	if err := os.Rename(pending, pending+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(db, pending); err != nil {
		t.Fatal(err)
	}
	if r.Finish(nil) == nil {
		t.Fatal("accepted substituted marker")
	}
	checkTrialFile(t, pending, "latest settings")
	checkTrialFile(t, tx.executable, "candidate")
	if err := os.Rename(pending+".real", pending); err != nil {
		t.Fatal(err)
	}
	if err := scanRecovery(t, db, tx.target, true, false).Finish(nil); err != nil {
		t.Fatal(err)
	}
	checkTrialFile(t, pending+".saved", "existing")
	checkTrialFile(t, db, "latest settings")
}

func TestRecoveryDownloadScope(t *testing.T) {
	db, tx := recoveryFixture(t, downloadPrefix+"123")
	// 模拟已清理进度标记后再次掉电, 同目录还留有下载到一半的候选程序.
	if err := os.Rename(tx.snapshot, tx.snapshot+".saved"); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Dir(tx.target)
	part := filepath.Join(bin, downloadPrefix+"456")
	trialFile(t, part, "partial")
	registerUpdate(t, db, trial(part, tx.target, db))
	foreign := []string{stagingPrefix + "987", stagingPrefix + "v1-139", downloadPrefix + "999", downloadPrefix, downloadPrefix + "7.bak", downloadPrefix + "12345678901", "x" + downloadPrefix + "1"}
	for _, name := range foreign {
		trialFile(t, filepath.Join(bin, name), "keep")
	}
	if err := scanRecovery(t, db, tx.target, false, false).Finish(nil); err != nil {
		t.Fatal(err)
	}
	if !absent(part) || !absent(tx.executable) {
		t.Fatal("orphaned downloads retained")
	}
	for _, name := range foreign {
		checkTrialFile(t, filepath.Join(bin, name), "keep")
	}
	checkTrialFile(t, tx.snapshot+".saved", "old snapshot")
}

func TestRecoveryPreservesUnsafeFiles(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replace func(string, string) error
	}{
		{"symlink", os.Symlink},
		{"hardlink", os.Link},
		{"permissions", func(_, path string) error { return os.WriteFile(path, []byte("other"), 0700) }},
		{"directory", func(_, path string) error { return os.Mkdir(path, 0700) }},
	} {
		for _, role := range []string{"candidate", "snapshot"} {
			t.Run(role+"/"+tc.name, func(t *testing.T) {
				db, tx := recoveryFixture(t, downloadPrefix+"789")
				path := tx.executable
				if role == "snapshot" {
					path = tx.snapshot
				}
				if err := os.Rename(path, path+".real"); err != nil {
					t.Fatal(err)
				}
				if err := tc.replace(path+".real", path); err != nil {
					t.Fatal(err)
				}
				if role == "snapshot" && tx.mark() == nil {
					t.Fatal("accepted unsafe snapshot")
				}
				if err := scanRecovery(t, db, tx.target, false, false).Finish(nil); !errors.Is(err, ErrCleanupConflict) {
					t.Fatal(err)
				}
				for _, file := range []string{tx.snapshot, tx.executable, path + ".real"} {
					if _, err := os.Lstat(file); err != nil {
						t.Fatal(err)
					}
				}
				checkTrialFile(t, db, "latest settings")
				checkTrialFile(t, tx.target, "installed")
			})
		}
	}
}
