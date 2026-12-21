package layout

import (
	"os"
	"path/filepath"
	"testing"
)

func dataFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"/etc", Dir} {
		if err := os.MkdirAll(filepath.Join(root, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	return root, filepath.Join(root, DataLink), filepath.Join(root, Data)
}

func TestPrepareData(t *testing.T) {
	for _, state := range []string{"fresh", "created", "legacy", "staged"} {
		t.Run(state, func(t *testing.T) {
			root, link, target := dataFixture(t)
			var old os.FileInfo
			if state == "created" {
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if state == "legacy" || state == "staged" {
				if err := os.Mkdir(link, 0700); err != nil {
					t.Fatal(err)
				}
				old, _ = os.Lstat(link)
				if state == "staged" {
					if err := os.Symlink(target, target); err != nil {
						t.Fatal(err)
					}
				}
				if dir, err := DataDir(root); err != nil || dir != link {
					t.Fatal(dir, err)
				}
			}
			if err := PrepareData(root, false); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Readlink(link); err == nil {
				t.Fatal("preflight installed link")
			}
			for range 2 {
				if err := PrepareData(root, true); err != nil {
					t.Fatal(err)
				}
				if dir, err := DataDir(root); err != nil || dir != target {
					t.Fatal(dir, err)
				}
				if to, err := os.Readlink(link); err != nil || to != target {
					t.Fatal(to, err)
				}
				info, err := os.Lstat(target)
				if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || old != nil && !os.SameFile(old, info) {
					t.Fatal(info, err)
				}
				old = info
			}
		})
	}
}

func TestDataConflict(t *testing.T) {
	for _, conflict := range []string{"link", "target", "shared", "dangling", "both", "ancestor"} {
		t.Run(conflict, func(t *testing.T) {
			root, link, target := dataFixture(t)
			want := target
			if conflict == "link" {
				want = t.TempDir()
			}
			var err error
			if conflict == "both" {
				err = os.Mkdir(link, 0700)
			} else {
				err = os.Symlink(want, link)
			}
			if err != nil {
				t.Fatal(err)
			}
			switch conflict {
			case "target":
				err = os.Symlink(t.TempDir(), target)
			case "dangling":
			default:
				err = os.Mkdir(target, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			if conflict == "shared" {
				if err := os.Chmod(target, 0755); err != nil {
					t.Fatal(err)
				}
			} else if conflict == "ancestor" {
				if err := os.Chmod(filepath.Dir(target), 0777); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.Lstat(link)
			for _, apply := range []bool{false, true} {
				if err := PrepareData(root, apply); err == nil {
					t.Fatal("accepted conflicting data directory", apply)
				}
			}
			if _, err := DataDir(root); err == nil && conflict != "both" {
				t.Fatal("followed unsafe link")
			}
			if after, err := os.Lstat(link); err != nil || !os.SameFile(before, after) {
				t.Fatal("changed original directory entry", err)
			}
		})
	}
}
