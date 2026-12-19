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

func TestNewSystemTaskAssets(t *testing.T) {
	const cron = "# BEGIN capybara-reboot-v1\n5 4 * * 2,0 /sbin/reboot\n# END capybara-reboot-v1\n"
	const keep = openwrt.LimitHookPath + "\n" + openwrt.LimitKeepPath + "\n"
	const guard = "chain capybara_access { counter drop; }\n"
	guardKeep := strings.Join(openwrt.AccessAssetPaths, "\n") + "\n"
	files := append([]string{openwrt.LimitKeepPath, openwrt.LimitHookPath}, list...)
	files = append(files, openwrt.AccessAssetPaths...)
	for _, tc := range []struct {
		path, content string
		want          error
	}{
		{openwrt.RootCrontabPath, cron, nil},
		{openwrt.RootCrontabPath, cron + "* * * * * echo other\n", ErrIncompatible},
		{openwrt.LimitKeepPath, keep, nil},
		{openwrt.LimitKeepPath, keep + "/etc/other\n", ErrInvalid},
		{openwrt.LimitHookPath, "#!/bin/sh\necho untrusted\n", ErrInvalid},
		{openwrt.AccessTablePath, guard, nil},
		{openwrt.AccessTablePath, guard + "extra\n", ErrInvalid},
		{openwrt.AccessKeepPath, guardKeep, nil},
		{openwrt.AccessKeepPath, guardKeep + "/etc/other\n", ErrInvalid},
		{"/lib/upgrade/keep.d/unrelated", keep, ErrInvalid},
	} {
		var buf bytes.Buffer
		w := tar.NewWriter(&buf)
		if err := w.WriteHeader(&config); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, "example"); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteHeader(&tar.Header{Name: strings.TrimPrefix(tc.path, "/"), Mode: 0755, Size: int64(len(tc.content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, tc.content); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		data, _, err := prepareAt(t.TempDir(), compress(t, buf.Bytes(), comment(firmware)), files, firmware, false)
		if err != tc.want {
			t.Fatalf("%s: got %v, want %v", tc.path, err, tc.want)
		}
		if err == nil {
			gz, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			r := tar.NewReader(gz)
			if _, err := r.Next(); err != nil {
				t.Fatal(err)
			}
			if h, err := r.Next(); err != nil || h.Mode != 0600 {
				t.Fatal("task permissions", err)
			}
			gz.Close()
		}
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
