package openwrt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"capybara/internal/layout"
)

func TestInstallResumeCopy(t *testing.T) {
	for _, tc := range []struct {
		name, prefix string
		mode         os.FileMode
		conflict     bool
	}{
		{"empty", "", 0600, false},
		{"partial", testProgram[:4], 0600, false},
		{"complete", testProgram, 0600, false},
		{"sealed", testProgram, 0755, false},
		{"edited", "other", 0600, true},
		{"writable", testProgram, 0666, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestInstaller(t)
			if err := s.directories(true); err != nil {
				t.Fatal(err)
			}
			a := installAsset{path: filepath.Join(s.root, layout.Program), data: strings.NewReader(testProgram), size: int64(len(testProgram))}
			if err := a.prepare(); err != nil {
				t.Fatal(err)
			}
			tmp := a.pending()
			if err := os.WriteFile(tmp, []byte(tc.prefix), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(tmp, tc.mode); err != nil {
				t.Fatal(err)
			}
			// 保留已完成的写入, 在第二次中断后继续验证恢复路径.
			s.fail = "start"
			if err := s.attempt(t); err == nil {
				t.Fatal("expected failure")
			}
			s.fail = ""
			err := s.attempt(t)
			if tc.conflict {
				if err == nil || s.starts != 0 {
					t.Fatal("used conflicting file")
				}
				if got, err := os.ReadFile(tmp); err != nil || string(got) != tc.prefix {
					t.Fatal(string(got), err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(s.program); err != nil || string(got) != testProgram {
				t.Fatal(string(got), err)
			}
			if _, err := os.Stat(tmp); !os.IsNotExist(err) {
				t.Fatal("staging file left behind", err)
			}
		})
	}
}

func TestInstallRechecksFilesBeforePublish(t *testing.T) {
	for _, replace := range []string{"source", "destination", "symlink"} {
		t.Run(replace, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "capybara")
			a := installAsset{path: path, data: strings.NewReader("abc"), size: 3}
			if err := a.prepare(); err != nil {
				t.Fatal(err)
			}
			switch replace {
			case "source":
				a.data = strings.NewReader("xyz")
			case "destination":
				if err := os.WriteFile(path, []byte("custom"), 0755); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink("missing", a.pending()); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.publish(); err == nil {
				t.Fatal("published conflicting file")
			}
			if got, err := os.ReadFile(path); replace == "destination" && string(got) != "custom" || replace != "destination" && !os.IsNotExist(err) {
				t.Fatal(string(got), err)
			}
		})
	}
}
