package update

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"capybara/internal/store"
)

// 子进程直接被 SIGKILL 终止, 绕过 defer. 分别检查固定路径的程序、SQLite 实际
// 提交的版本和业务数据, 以及恢复期间再次掉电时是否仍能继续启动.
func TestPowerLoss(t *testing.T) {
	const key = "CAPYBARA_TEST_POWER_CUT"
	if dir := os.Getenv(key); dir != "" {
		crashDuringUpgrade(t, dir, os.Getenv("CAPYBARA_CUT_AT"))
		t.Fatal("child survived power cut")
	}
	for _, phase := range []string{"snapshot", "marked", "migrating", "renamed", "synced", "committed"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "capybara")
			path := filepath.Join(dir, "data", "state.db")
			staged := filepath.Join(dir, downloadPrefix+"123")
			tx := trial(staged, target, path)
			trialFile(t, target, "installed")
			trialFile(t, staged, "candidate")
			if err := os.Chmod(staged, 0755); err != nil {
				t.Fatal(err)
			}
			version := seedUpgrade(t, path, tx.snapshot)
			registerUpdate(t, path, tx)
			cut := func(when string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPowerLoss$")
				cmd.Env = append(os.Environ(), key+"="+dir, "CAPYBARA_CUT_AT="+when)
				out, err := cmd.CombinedOutput()
				var failure *exec.ExitError
				if ctx.Err() != nil || !errors.As(err, &failure) || failure.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
					t.Fatalf("power cut at %s: %v %s", when, err, out)
				}
			}
			cut(phase)
			switched := phase == "renamed" || phase == "synced" || phase == "committed"
			oldOrNew := "installed"
			if switched {
				oldOrNew = "candidate"
			}
			checkTrialFile(t, target, oldOrNew)
			checkUpgrade(t, path, version)

			if switched {
				cut("retry")
				checkUpgrade(t, path, version)
			}
			r, err := recoverAt(path, target)
			if err != nil || r.Resumed != switched || r.Reverted == switched {
				t.Fatalf("startup state %+v: %v", r, err)
			}
			if switched {
				db, err := store.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			if err := r.Finish(nil); err != nil {
				t.Fatal(err)
			}
			checkUpgrade(t, path, version)
			r, err = recoverAt(path, target)
			if err != nil || r.Resumed || r.Reverted || !absent(staged) || !absent(tx.snapshot) || !absent(tx.snapshot+pendingSuffix) {
				t.Fatalf("second boot: %+v %v", r, err)
			}
		})
	}
}

func crashDuringUpgrade(t *testing.T, dir, phase string) {
	path := filepath.Join(dir, "data", "state.db")
	target := filepath.Join(dir, "capybara")
	tx := trial(filepath.Join(dir, downloadPrefix+"123"), target, path)
	cut := func(at string) {
		if phase == at {
			t.Fatal(syscall.Kill(os.Getpid(), syscall.SIGKILL))
		}
	}
	cut("snapshot")
	if phase == "retry" {
		if r, err := recoverAt(path, target); err != nil || !r.Resumed {
			t.Fatalf("restart: %+v %v", r, err)
		}
	} else if err := tx.mark(); err != nil {
		t.Fatal(err)
	}
	cut("marked")
	m, err := store.Prepare(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	cut("migrating")
	cut("retry")
	if phase == "renamed" {
		if err := os.Rename(tx.executable, target); err != nil {
			t.Fatal(err)
		}
		cut("renamed")
	}
	if err := tx.Activate(); err != nil {
		t.Fatal(err)
	}
	cut("synced")
	db, err := m.Commit()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cut("committed")
}

// 快照后再次提交配置, 验证恢复始终保留主库中已提交的最新数据.
func seedUpgrade(t *testing.T, path, snapshot string) int {
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Create(t.Context(), "", [32]byte{1}); err != nil {
		t.Fatal(err)
	}
	started := time.Unix(1700000000, 0).UTC()
	if err := db.RecordShutdown(t.Context(), "previous", started, started.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var version int
	if err := raw.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	trialFile(t, snapshot, "")
	if _, err := raw.Exec("VACUUM INTO ?", snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("UPDATE settings SET port=9030"); err != nil {
		t.Fatal(err)
	}
	return version
}

func checkUpgrade(t *testing.T, path string, want int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, port, sessions int
	var bootID, integrity string
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != want {
		t.Fatalf("database version %d, want %d: %v", version, want, err)
	}
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity %q: %v", integrity, err)
	}
	err = db.QueryRow(`SELECT port,(SELECT count(*) FROM sessions),(SELECT boot_id FROM power_cycles) FROM settings`).Scan(&port, &sessions, &bootID)
	if err != nil || port != 9030 || sessions != 1 || bootID != "previous" {
		t.Fatalf("lost data: %d %d %s %v", port, sessions, bootID, err)
	}
}
