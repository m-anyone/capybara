package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

const legacyCron = "# BEGIN capybara-reboot-v1\n5 4 * * 2,0 /sbin/reboot\n# END capybara-reboot-v1\n"

func taskArchive(t *testing.T, path, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	if err := w.WriteHeader(&config); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "example"); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteHeader(&tar.Header{Name: strings.TrimPrefix(path, "/"), Mode: 0755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return compress(t, buf.Bytes(), comment(firmware))
}

func taskContent(t *testing.T, data []byte) string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	r := tar.NewReader(gz)
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if h, err := r.Next(); err != nil || h.Mode != 0600 {
		t.Fatal("task permissions", err)
	}
	content, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestNewSystemTaskAssets(t *testing.T) {
	const keep = openwrt.LimitHookPath + "\n" + openwrt.LimitKeepPath + "\n"
	const guard = "chain capybara_access { counter drop; }\n"
	guardKeep := strings.Join(openwrt.AccessAssetPaths, "\n") + "\n"
	files := append([]string{openwrt.LimitKeepPath, openwrt.LimitHookPath}, list...)
	files = append(files, openwrt.AccessAssetPaths...)
	for _, tc := range []struct {
		path, content string
		want          error
	}{
		{openwrt.RootCrontabPath, legacyCron, nil},
		{openwrt.RootCrontabPath, legacyCron + "* * * * * echo other\n", ErrIncompatible},
		{openwrt.LimitKeepPath, keep, nil},
		{openwrt.LimitKeepPath, keep + "/etc/other\n", ErrInvalid},
		{openwrt.LimitHookPath, "#!/bin/sh\necho untrusted\n", ErrInvalid},
		{openwrt.AccessTablePath, guard, nil},
		{openwrt.AccessTablePath, guard + "extra\n", ErrInvalid},
		{openwrt.AccessKeepPath, guardKeep, nil},
		{openwrt.AccessKeepPath, guardKeep + "/etc/other\n", ErrInvalid},
		{"/lib/upgrade/keep.d/unrelated", keep, ErrInvalid},
	} {
		data, _, err := prepareAt(t.TempDir(), taskArchive(t, tc.path, tc.content), files, firmware, false)
		if err != tc.want {
			t.Fatalf("%s: got %v, want %v", tc.path, err, tc.want)
		}
		if err == nil {
			content := taskContent(t, data)
			if tc.path == openwrt.RootCrontabPath && (content == legacyCron || !openwrt.ValidManagedCrontab([]byte(content))) {
				t.Fatal("missing guarded schedule on new device")
			}
		}
	}
}

func TestRestoreCrontab(t *testing.T) {
	root := t.TempDir()
	files := append([]string{openwrt.RootCrontabPath}, list...)
	const before, after = "0 1 * * * /sbin/reboot\r\n", "# other task\n"
	current, err := openwrt.UpgradeManagedCrontab([]byte(legacyCron))
	if err != nil || string(current) == legacyCron {
		t.Fatal("upgrade legacy fixture", err)
	}
	for _, tc := range []struct {
		content, want string
		exporting     bool
	}{
		{before + legacyCron + after, before + legacyCron + after, true},
		{before + legacyCron + after, before + string(current) + after, false},
		{before + string(current) + after, before + string(current) + after, false},
		{before + after, before + after, false},
	} {
		data, _, err := prepareAt(root, taskArchive(t, openwrt.RootCrontabPath, tc.content), files, firmware, tc.exporting)
		if err != nil || taskContent(t, data) != tc.want {
			t.Fatalf("crontab exporting=%t: %v", tc.exporting, err)
		}
	}
	// 原始文件恰好达到上限时, 新命令新增的字节也在校验范围内.
	full := strings.Repeat("#", openwrt.MaxCrontabBytes-len(legacyCron)-1) + "\n" + legacyCron
	for _, body := range []string{full, full + "\n", legacyCron + legacyCron, strings.Replace(legacyCron, "/sbin/reboot", "other", 1)} {
		data, _, err := prepareAt(root, taskArchive(t, openwrt.RootCrontabPath, body), files, firmware, false)
		if err != ErrInvalid || data != nil {
			t.Fatalf("accepted invalid crontab: %v", err)
		}
	}
}

func TestCrontabUpgradeRespectsArchiveSize(t *testing.T) {
	// 任务表占满首个数据块, 剩余空间用普通文件填满. 升级后将多占一个块.
	files := append([]string{openwrt.RootCrontabPath}, list...)
	raw := rawTar(t, tar.Header{Name: "etc/crontabs/root", Mode: 0600, Size: 512}, config,
		tar.Header{Name: "etc/profile", Mode: 0600, Size: MaxBytes - 7*512})
	copy(raw[512:], legacyCron+"#")
	if len(raw) != MaxBytes {
		t.Fatal("unexpected fixture size", len(raw))
	}
	data, _, err := prepareAt(t.TempDir(), compress(t, raw, comment(firmware)), files, firmware, false)
	if err != ErrTooLarge || data != nil {
		t.Fatal("accepted oversized upgraded tar", err)
	}
}

func TestAccessAssetsRejectAlteredContents(t *testing.T) {
	root := t.TempDir()
	files := append([]string{"/etc/config/system"}, openwrt.AccessAssetPaths...)
	for _, path := range openwrt.AccessAssetPaths {
		name := strings.TrimPrefix(path, "/")
		if !validName(name) || !managedAsset(path) || excluded(name) {
			t.Fatalf("missing managed access file %q", path)
		}
		raw := rawTar(t, config, tar.Header{Name: name, Mode: 0600, Size: 9})
		for _, exporting := range []bool{true, false} {
			if out, _, err := prepareAt(root, compress(t, raw, comment(firmware)), files, firmware, exporting); err != ErrInvalid || out != nil {
				t.Fatalf("altered %s, exporting=%t: %v", path, exporting, err)
			}
		}
	}
}
