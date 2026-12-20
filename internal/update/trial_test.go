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

func TestTrialActivationFailure(t *testing.T) {
	dir := t.TempDir()
	database := filepath.Join(dir, "state.db")
	tx := trial(filepath.Join(dir, downloadPrefix+"100"), filepath.Join(dir, "installed"), database)
	trialFile(t, tx.target, "installed")
	trialFile(t, tx.snapshot, "snapshot")
	trialFile(t, tx.executable, "candidate")
	trialFile(t, database, "live data")
	if err := os.Chmod(tx.executable, 0755); err != nil {
		t.Fatal(err)
	}
	registerUpdate(t, database, tx)
	if err := tx.mark(); err != nil {
		t.Fatal(err)
	}
	moveCleanupFile(t, tx.target, tx.target+".old")
	trialFile(t, tx.target, "replacement")
	if tx.Activate() == nil || tx.executable == "" {
		t.Fatal("expected install failure before switching")
	}
	if err := tx.cleanup(); err != nil {
		t.Fatal(err)
	}
	checkTrialFile(t, tx.target, "replacement")
	checkTrialFile(t, database, "live data")
	if !absent(tx.executable) || !absent(tx.snapshot) {
		t.Fatal("stale update files")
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
