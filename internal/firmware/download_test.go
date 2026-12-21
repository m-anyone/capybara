package firmware

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	nextVersion = "25.12.7"
	testPayload = "verified OpenWrt image"
)

func downloadFixture(t *testing.T) (*Client, Device) {
	t.Helper()
	root, db, _ := backupFixture(t, false)
	c := New(db.Snapshot)
	c.root = root
	executableFixture(t, root, owut)
	executableFixture(t, root, sysupgrade)
	if err := os.Mkdir(filepath.Join(root, "tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	c.run = func(cmd *exec.Cmd) error { return probe(cmd, deviceJSON) }
	d, err := c.Inspect(t.Context())
	if err != nil || d.Unsupported != "" || d.NeedsSetup {
		t.Fatal(d, err)
	}
	return c, d
}

// 模拟 owut 生成镜像和 ASU 构建清单. 请求目标与文件名均由服务端指定.
func simulateBuild(cmd *exec.Cmd, fail string) error {
	if cmd.Path != owut {
		return probe(cmd, deviceJSON)
	}
	if len(cmd.Args) != 6 || !slices.Equal(cmd.Args[1:5], []string{"download", "--version-to", nextVersion, "--image"}) {
		return errors.New("unexpected arguments")
	}
	path := cmd.Args[5]
	if fail == "download" {
		return os.ErrPermission
	}
	if fail != "missing" {
		if err := os.WriteFile(path, []byte(testPayload), 0600); err != nil {
			return err
		}
	}
	if fail == "manifest" {
		return nil
	}
	version, target := nextVersion, "armsr/armv8"
	if fail == "version" {
		version = "25.12.6"
	}
	if fail == "target" {
		target = "mediatek/filogic"
	}
	payload := testPayload
	if fail == "digest" {
		payload = "wrong"
	}
	data := fmt.Sprintf(`{"version_number":%q,"target":%q,"id":"generic","images":[{"type":"combined-efi","filesystem":"squashfs","sha256":"%x"}]}`, version, target, sha256.Sum256([]byte(payload)))
	switch fail {
	case "profile":
		data = strings.Replace(data, "generic", "other", 1)
	case "filesystem":
		data = strings.Replace(data, "squashfs", "ext4", 1)
	case "kind":
		data = strings.Replace(data, "combined-efi", "rootfs", 1)
	}
	return os.WriteFile(strings.TrimSuffix(path, ".bin")+"-manifest.json", []byte(data), 0600)
}

func stageFixture(t *testing.T, c *Client, d Device) Image {
	t.Helper()
	c.run = func(cmd *exec.Cmd) error { return simulateBuild(cmd, "") }
	var received int64
	image, err := c.Download(t.Context(), d, nextVersion, func(p Progress) { received = p.Size })
	if err != nil || received != int64(len(testPayload)) || image.Size != received || image.Version != nextVersion {
		t.Fatal(image, err, received)
	}
	t.Cleanup(func() { c.Cleanup(image) })
	return image
}

func TestDownloadVerifiesBuildAndCleansFailedAttempts(t *testing.T) {
	c, d := downloadFixture(t)
	tmp := filepath.Join(c.root, "tmp")
	for _, version := range []string{"25.12.6", "25.12.5", "26.01.0", "25.12.7-rc1", "--force"} {
		if _, err := c.Download(t.Context(), d, version, func(Progress) {}); err != errChanged {
			t.Fatal(version, err)
		}
	}
	for _, fail := range []string{"download", "missing", "manifest", "version", "target", "profile", "filesystem", "kind", "digest"} {
		c.run = func(cmd *exec.Cmd) error { return simulateBuild(cmd, fail) }
		expected := errVerify
		if fail == "download" {
			expected = errDownload
		}
		if _, err := c.Download(t.Context(), d, nextVersion, func(Progress) {}); err != expected {
			t.Fatal(fail, err)
		}
		if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
	s := stageFixture(t, c, d)
	reclaim(tmp)
	if _, err := os.Stat(s.path); err != nil {
		t.Fatal("live download reclaimed", err)
	}
	if err := s.lock.Close(); err != nil {
		t.Fatal(err)
	}
	// 模拟进程中断后重新下载. 保留管理员创建的同前缀目录.
	unrelated := filepath.Join(tmp, stagePrefix+"other")
	if err := os.Mkdir(unrelated, 0700); err != nil {
		t.Fatal(err)
	}
	stageFixture(t, c, d)
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Fatal("abandoned image", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadBuildQueue(t *testing.T) {
	var log buildLog
	for _, s := range []string{strings.Repeat("x", 8000), "\nStatus:   que", "ued - 164 ahead of you\r\nProgress: 4s total\n"} {
		if n, err := log.Write([]byte(s)); n != len(s) || err != nil || len(log.line) > 512 {
			t.Fatal("invalid output handling", n, err)
		}
	}
	if n := log.ahead.Load(); n == nil || *n != 164 {
		t.Fatal("missing position")
	}
	fmt.Fprintln(&log, "Status:   queued - 0 ahead of you")
	if n := log.ahead.Load(); n == nil || *n != 0 {
		t.Fatal("missing head of queue")
	}
	fmt.Fprintln(&log, "Status:   started - building")
	if log.ahead.Load() != nil || log.overloaded {
		t.Fatal("still queued")
	}
	c, d := downloadFixture(t)
	c.run = func(cmd *exec.Cmd) error {
		if cmd.Path != owut {
			return probe(cmd, deviceJSON)
		}
		fmt.Fprintln(cmd.Stderr, "ERROR: Build failed with status 529 (private details)")
		return os.ErrInvalid
	}
	if _, err := c.Download(t.Context(), d, nextVersion, func(Progress) {}); err != errQueue || strings.Contains(Message(err), "private") {
		t.Fatal(err)
	}
}

func TestRouterImageTypes(t *testing.T) {
	d := Device{target: "mediatek/filogic", board: "glinet,gl-mt6000"}
	if !d.matchesProfile("glinet_gl-mt6000", nil) || !d.matchesProfile("other", []string{d.board}) ||
		d.matchesProfile("other", nil) || !d.matchesType("sysupgrade") || d.matchesType("factory") {
		t.Fatal("router profile or image type mismatch")
	}
	d.imageType = "sdcard"
	if d.matchesType("sysupgrade") || !d.matchesType("sdcard") {
		t.Fatal("boot image type ignored")
	}
}
