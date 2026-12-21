package update

import (
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/layout"
)

func legacyProgram(t *testing.T) (string, *Program, Release) {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"/usr/bin", "/proc/self", layout.Dir, layout.DataLink} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	p, release, _ := spaceFixture(t)
	entry := filepath.Join(root, layout.Bin)
	db := filepath.Join(root, layout.DataLink, "state.db")
	moveCleanupFile(t, p.path, entry)
	moveCleanupFile(t, p.database, db)
	p.path, p.database = entry, db
	if err := os.Symlink(entry, filepath.Join(root, "/proc/self/exe")); err != nil {
		t.Fatal(err)
	}
	return root, p, release
}

func TestRefreshInstallation(t *testing.T) {
	root, p, release := legacyProgram(t)
	entry, db := p.path, p.database
	target := filepath.Join(root, layout.Program)
	nextDB := filepath.Join(root, layout.Data, filepath.Base(db))
	if !p.supported(root) || p.refreshInstallation(root, nextDB) != errInstall {
		t.Fatal("accepted a database move before migration")
	}
	// 第一次只迁走数据库, 更新器继续使用原程序.
	if err := layout.PrepareData(root, true); err != nil {
		t.Fatal(err)
	}
	if err := p.refreshInstallation(root, nextDB); err != nil || p.path != entry || p.database != nextDB {
		t.Fatal("partial migration", err)
	}
	info, err := os.Lstat(entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := layout.Migrate(entry, target, info); err != nil {
		t.Fatal(err)
	}
	if p.supported(root) {
		t.Fatal("accepted stale path")
	}
	// 设置页可在后台重试迁移时查询支持状态.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			p.supported(root)
		}
	}()
	for range 2 {
		if err := p.refreshInstallation(root, nextDB); err != nil {
			t.Fatal(err)
		}
	}
	<-done
	if !p.supported(root) || p.path != target || p.database != nextDB {
		t.Fatal("migration disabled online updates")
	}
	if err := p.stage(t.Context(), release, nil); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p.staged) != filepath.Dir(target) || filepath.Dir(p.files.receipt.path) != filepath.Dir(nextDB) {
		t.Fatal("candidate or receipt stored in old location")
	}
}

func TestRefreshInstallationKeepsDownload(t *testing.T) {
	root, p, release := legacyProgram(t)
	if err := p.stage(t.Context(), release, nil); err != nil {
		t.Fatal(err)
	}
	entry, db, staged, files := p.path, p.database, p.staged, p.files
	if err := layout.PrepareData(root, true); err != nil {
		t.Fatal(err)
	}
	if !p.HasStaged() || p.refreshInstallation(root, filepath.Join(root, layout.Data, "state.db")) != errInstall ||
		p.path != entry || p.database != db || p.staged != staged || p.files != files {
		t.Fatal("changed pending download")
	}
	if err := p.verify(t.Context(), release); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshInstallationConflict(t *testing.T) {
	root, p, _ := legacyProgram(t)
	entry, db := p.path, p.database
	for _, path := range []string{"", entry + ".other", filepath.Join(root, layout.Program)} {
		p.path = path
		if p.refreshInstallation(root, db) != errInstall || p.path != path {
			t.Fatal("accepted unexpected origin", path)
		}
	}
	p.path = entry
	if p.refreshInstallation(root, db+".other") != errInstall || p.database != db {
		t.Fatal("accepted unexpected database")
	}
	self := filepath.Join(root, "/proc/self/exe")
	moveCleanupFile(t, self, self+".old")
	trialFile(t, self, "other executable")
	if p.refreshInstallation(root, db) != errInstall || p.supported(root) {
		t.Fatal("accepted unrelated executable")
	}
}
