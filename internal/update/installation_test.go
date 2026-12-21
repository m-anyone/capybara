package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallationPath(t *testing.T) {
	for _, kind := range []string{"legacy", "linked", "other", "indirect", "missing", "writable-opt", "writable-dir", "writable-program"} {
		t.Run(kind, func(t *testing.T) {
			entry := filepath.Join(t.TempDir(), "capybara")
			opt := t.TempDir()
			target := filepath.Join(opt, "capybara", "capybara")
			if err := os.Mkdir(filepath.Dir(target), 0755); err != nil {
				t.Fatal(err)
			}
			link, want := target, ""
			switch kind {
			case "legacy":
				trialFile(t, entry, "legacy")
				want = entry
			case "linked":
				want = target
			case "other":
				link = target + ".other"
				trialFile(t, link, "custom")
			case "indirect":
				trialFile(t, target+".other", "custom")
				if err := os.Symlink(target+".other", target); err != nil {
					t.Fatal(err)
				}
			case "writable-opt", "writable-dir":
				dir := filepath.Dir(target)
				if kind == "writable-opt" {
					dir = opt
				}
				if err := os.Chmod(dir, 0777); err != nil {
					t.Fatal(err)
				}
			}
			if kind != "legacy" {
				if err := os.Symlink(link, entry); err != nil {
					t.Fatal(err)
				}
			}
			if kind != "missing" && kind != "indirect" {
				trialFile(t, target, "program")
			}
			if kind == "writable-program" {
				if err := os.Chmod(target, 0777); err != nil {
					t.Fatal(err)
				}
			}
			if got := installationPath(entry, target); got != want {
				t.Fatalf("resolved %q, want %q", got, want)
			}
		})
	}
}

func TestLinkedTrialAndRecovery(t *testing.T) {
	for _, change := range []bool{false, true} {
		db, tx := recoveryFixture(t, downloadPrefix+"63")
		tx.entry = filepath.Join(t.TempDir(), "capybara")
		if err := os.Symlink(tx.target, tx.entry); err != nil {
			t.Fatal(err)
		}
		if err := tx.mark(); err != nil {
			t.Fatal(err)
		}
		// 试运行期间重新指向其它程序, 保留原来的程序和管理员设置的链接.
		if change {
			moveCleanupFile(t, tx.entry, tx.entry+".old")
			if err := os.Symlink("custom", tx.entry); err != nil {
				t.Fatal(err)
			}
			if !errors.Is(tx.Activate(), ErrVerification) {
				t.Fatal("activated after link replacement")
			}
			checkTrialFile(t, tx.target, "installed")
			if link, err := os.Readlink(tx.entry); err != nil || link != "custom" {
				t.Fatal("replaced administrator link", link, err)
			}
			continue
		}
		if err := tx.Activate(); err != nil {
			t.Fatal(err)
		}
		// 模拟切换后断电, 由入口重新定位实际目录中的更新文件.
		target := installationPath(tx.entry, tx.target)
		if target != tx.target {
			t.Fatal("lost program link")
		}
		if err := scanRecovery(t, db, target, false, true).Finish(nil); err != nil {
			t.Fatal(err)
		}
		checkTrialFile(t, tx.entry, "candidate")
	}
}
