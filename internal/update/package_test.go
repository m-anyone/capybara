package update

import (
	"bytes"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// 发布前用在线更新器读取实际产物, 核对平台包名, 文件布局和解包内容.
func TestBuildPackage(t *testing.T) {
	root := os.Getenv("CAPYBARA_BUILD_DIR")
	if root == "" {
		t.Skip("requires make build")
	}
	compressed, err := os.Open(filepath.Join(root, assetName))
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	before, after := sha256.New(), sha256.New()
	if err := unpack(compressed, writeTo(after)); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Open(filepath.Join(root, "linux-arm64", "capybara"))
	if err != nil {
		t.Fatal(err)
	}
	defer binary.Close()
	if _, err := io.Copy(before, binary); err != nil || !bytes.Equal(before.Sum(nil), after.Sum(nil)) {
		t.Fatal("release differs from executable", err)
	}
}
