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
			trialFile(t, target, "v6")
			trialFile(t, staged, "v9")
			if err := os.Chmod(staged, 0755); err != nil {
				t.Fatal(err)
			}
			seedUpgrade(t, path, tx.snapshot)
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
			oldOrNew := "v6"
			if switched {
				oldOrNew = "v9"
			}
			checkTrialFile(t, target, oldOrNew)
			version := 6
			if phase == "committed" {
				version = 9
			}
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
				version = 9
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

// 构造真实的 v6 库, 快照之后再模拟一次已提交的配置更新.
func seedUpgrade(t *testing.T, path, snapshot string) {
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Create(t.Context(), "", [32]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetDeviceNote(t.Context(), "02:00:00:00:00:01", "", "手机"); err != nil {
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
	if _, err := raw.Exec("DROP TABLE config_import_step; DROP TABLE config_import; DROP TABLE traffic_archive_days; DROP TABLE traffic_totals; DROP TABLE traffic_resets; PRAGMA user_version=6"); err != nil {
		t.Fatal(err)
	}
	trialFile(t, snapshot, "")
	if _, err := raw.Exec("VACUUM INTO ?", snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("UPDATE settings SET port=9030"); err != nil {
		t.Fatal(err)
	}
}

func checkUpgrade(t *testing.T, path string, want int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, port, sessions int
	var note, integrity string
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != want {
		t.Fatalf("database version %d, want %d: %v", version, want, err)
	}
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity %q: %v", integrity, err)
	}
	if err := db.QueryRow("SELECT port,(SELECT count(*) FROM sessions),(SELECT note FROM device_notes) FROM settings").Scan(&port, &sessions, &note); err != nil || port != 9030 || sessions != 1 || note != "手机" {
		t.Fatalf("lost data: %d %d %s %v", port, sessions, note, err)
	}
}
