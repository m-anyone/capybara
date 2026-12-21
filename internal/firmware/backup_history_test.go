package firmware

import (
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/layout"
)

func TestBuildBackupHistory(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		root, db, data := backupFixture(t, legacy)
		schema := "/before-schema10.liakFL"
		want := map[string]os.FileMode{
			data + schema + "/capybara": 0755, data + schema + "/capybara.db": 0600,
			"/etc/nlbwmon-data/20261219.db.gz": 0640, "/etc/nlbwmon-daily/20261218.db": 0600,
		}
		for name, mode := range want {
			full := filepath.Join(root, name)
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(name), mode); err != nil {
				t.Fatal(err)
			}
		}
		other := "/etc/nlbwmon-data/20260229.db.gz"
		if err := os.WriteFile(filepath.Join(root, other), []byte("other"), 0600); err != nil {
			t.Fatal(err)
		}
		native := nativeBackup(t, "", layout.DataLink+schema+"/capybara.db", "/etc/nlbwmon-data/20261219.db.gz")
		backup, err := buildBackup(t.Context(), root, t.TempDir(), native, db.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		headers, files := readBackup(t, backup)
		for name, mode := range want {
			if headers[filepath.Dir(name)+"/"].Mode != 0700 || headers[name].Mode != int64(mode) || string(files[name]) != name {
				t.Fatal("incorrect history", name)
			}
		}
		if files[other] != nil || !legacy && files[layout.DataLink+schema+"/capybara.db"] != nil {
			t.Fatal("unexpected history")
		}
	}
}

func TestBuildBackupUnsafeHistory(t *testing.T) {
	root, db, _ := backupFixture(t, false)
	dir := filepath.Join(root, "/etc/nlbwmon-daily")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, layout.Program), filepath.Join(dir, "20261219.db")); err != nil {
		t.Fatal(err)
	}
	if name, err := buildBackup(t.Context(), root, t.TempDir(), nativeBackup(t, ""), db.Snapshot); err == nil || name != "" {
		t.Fatal("accepted linked archive")
	}
}
