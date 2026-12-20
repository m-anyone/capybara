package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestRenameNew(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "final")
	// 多个发布方同时提交时, 只有成功的临时文件会从原路径消失.
	var sources [8]string
	var result [len(sources)]error
	start := make(chan struct{})
	done := make(chan struct{}, len(sources))
	for i := range sources {
		sources[i] = filepath.Join(dir, strconv.Itoa(i))
		if err := os.WriteFile(sources[i], []byte(sources[i]), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range sources {
		go func() {
			<-start
			result[i] = RenameNew(sources[i], dst)
			done <- struct{}{}
		}()
	}
	close(start)
	for range sources {
		<-done
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range sources {
		value, err := os.ReadFile(name)
		if result[i] == nil {
			if string(data) != name || !os.IsNotExist(err) {
				t.Fatal("inconsistent publication", name, err)
			}
		} else if !errors.Is(result[i], os.ErrExist) || err != nil || string(value) != name {
			t.Fatal("source lost on conflict", name, result[i], err)
		}
	}
}

func TestRenameNewProtectsDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	if err := os.WriteFile(src, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", dst); err != nil {
		t.Fatal(err)
	}
	if err := RenameNew(src, dst); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if link, err := os.Readlink(dst); err != nil || link != "missing" {
		t.Fatal(link, err)
	}
}
