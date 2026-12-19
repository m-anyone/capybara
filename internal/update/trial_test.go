package update

import (
	"os"
	"path/filepath"
	"testing"
)

func trialFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkTrialFile(t *testing.T, path, want string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Fatalf("%s: got %q %v, want %q", path, data, err, want)
	}
}

func TestTrialCommitOrRecover(t *testing.T) {
	for _, state := range []string{"accept", "failed", "rename-error"} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			tx := trial(filepath.Join(dir, stagingPrefix+"test"), filepath.Join(dir, "capybara"), filepath.Join(dir, "service.db"))
			staged := tx.executable
			trialFile(t, tx.target, "previous")
			trialFile(t, tx.snapshot, "previous data")
			trialFile(t, tx.executable, "candidate")
			trialFile(t, tx.database, "migrated")
			// 用户在候选版本启动和校验期间仍能通过固定路径启动原版.
			checkTrialFile(t, tx.target, "previous")
			if state == "accept" {
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				if err := tx.Rollback(); err != nil {
					t.Fatal(err)
				}
				checkTrialFile(t, tx.target, "candidate")
				checkTrialFile(t, tx.database, "migrated")
			} else {
				if state == "rename-error" {
					target := tx.target
					tx.target = dir
					if tx.Commit() == nil {
						t.Fatal("expected install failure")
					}
					tx.target = target
				}
				if err := tx.restore(); err != nil {
					t.Fatal(err)
				}
				checkTrialFile(t, tx.target, "previous")
				checkTrialFile(t, tx.database, "previous data")
			}
			for _, path := range []string{tx.snapshot, staged} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("left %s", path)
				}
			}
		})
	}
}

func TestTrialIdentityAndRollbackFlag(t *testing.T) {
	t.Setenv(trialKey, "1")
	if _, err := BeginTrial(t.TempDir()); err == nil {
		t.Fatal("accepted unrelated executable")
	}
	if tx, err := BeginTrial("test"); tx != nil || err != nil {
		t.Fatalf("trial flag leaked: %v %v", tx, err)
	}
	t.Setenv(rolledBack, "1")
	if !WasRolledBack() || WasRolledBack() {
		t.Fatal("failed to consume rollback flag")
	}
}
