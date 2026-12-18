package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"

	"capybara/internal/openwrt"
)

var firmware = openwrt.FirmwareIdentity{Board: "glinet,gl-mt6000", Model: "GL-MT6000 测试", Target: "mediatek/filogic", Version: "25.12.6"}
var config = tar.Header{Name: "etc/config/system", Mode: 0600, Typeflag: tar.TypeReg, Size: 7}
var list = []string{"/etc/config/system", "/etc/shadow", "/etc/profile", "/etc/dropbear/key", "/etc/capybara/capybara.db"}

func rawTar(t *testing.T, headers ...tar.Header) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, h := range headers {
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := w.Write(bytes.Repeat([]byte("x"), int(h.Size))); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func compress(t *testing.T, raw []byte, meta string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	w.Comment = meta
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestPrepareRoundTrip(t *testing.T) {
	root := t.TempDir()
	// sysupgrade 会生成服务控制脚本. 自定义清单也可能包含本机应用数据库.
	raw := rawTar(t, tar.Header{Name: "etc/uci-defaults/10_disable_services", Mode: 0644, Size: 3, Format: tar.FormatGNU}, config,
		tar.Header{Name: "etc/capybara/capybara.db", Mode: 0600, Size: 16},
		tar.Header{Name: "etc/shadow", Mode: 0644, Size: 3}, tar.Header{Name: "etc/dropbear/key", Mode: 0600},
		tar.Header{Name: "etc/profile", Mode: 0755})
	archive, summary, err := prepareAt(root, compress(t, raw, ""), list, firmware, true)
	if err != nil || summary.Files != 4 || summary.FirmwareIdentity != firmware {
		t.Fatalf("export: %+v, %v", summary, err)
	}
	next := firmware
	next.Version = "25.12.7"
	safe, preview, err := prepareAt(root, archive, list, next, false)
	if err != nil || preview != summary {
		t.Fatalf("import: %+v, %v", preview, err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(safe))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	if gz.Comment != "" {
		t.Fatal("metadata retained in native archive")
	}
	want := map[string]int64{"etc/config/system": 0600, "etc/shadow": 0600, "etc/dropbear/key": 0600, "etc/profile": 0755}
	r := tar.NewReader(gz)
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Mode != want[h.Name] || h.Typeflag != tar.TypeReg || h.Format != tar.FormatUSTAR {
			t.Errorf("unexpected entry %+v", h)
		}
		if data, err := io.ReadAll(r); err != nil || h.Name == config.Name && string(data) != "xxxxxxx" {
			t.Errorf("invalid contents: %v", err)
		}
		delete(want, h.Name)
	}
	if len(want) != 0 {
		t.Fatal(want)
	}
}

func TestIdentity(t *testing.T) {
	raw := rawTar(t, config)
	run := func(source, target openwrt.FirmwareIdentity, want error) {
		t.Helper()
		_, _, err := Prepare(compress(t, raw, comment(source)), list, target, false)
		if err != want {
			t.Errorf("%+v -> %+v: %v, want %v", source, target, err, want)
		}
	}
	for _, change := range []func(*openwrt.FirmwareIdentity){
		func(id *openwrt.FirmwareIdentity) { id.Board = "other" },
		func(id *openwrt.FirmwareIdentity) { id.Target = "other" },
		func(id *openwrt.FirmwareIdentity) { id.Version = "25.11.6" },
		func(id *openwrt.FirmwareIdentity) { id.Version = "25.12-SNAPSHOT" },
	} {
		other := firmware
		change(&other)
		run(firmware, other, ErrIncompatible)
	}
	snapshot := firmware
	snapshot.Version = "SNAPSHOT"
	run(snapshot, snapshot, nil)
	other := snapshot
	other.Version = "25.12-SNAPSHOT"
	run(snapshot, other, ErrIncompatible)
	other.Model = ""
	run(other, firmware, ErrInvalid)
	for _, meta := range []string{"", `{}`, `{"format":"capybara-openwrt","version":2}`, comment(firmware) + "{}"} {
		if _, _, err := Prepare(compress(t, raw, meta), list, firmware, false); err != ErrInvalid {
			t.Errorf("marker: %v", err)
		}
	}
}

func TestArchiveEntryRejection(t *testing.T) {
	check := func(headers ...tar.Header) {
		t.Helper()
		data := compress(t, rawTar(t, headers...), comment(firmware))
		if out, summary, err := prepareAt(t.TempDir(), data, list, firmware, false); err != ErrInvalid || out != nil || summary.Files != 0 {
			t.Errorf("accepted invalid entries %+v, %v", headers, err)
		}
	}
	check(tar.Header{Name: "etc/profile", Mode: 0644})
	check(config, config)
	unavailable := rawTar(t, config, tar.Header{Name: "etc/config/optional", Mode: 0644})
	if _, _, err := Prepare(compress(t, unavailable, comment(firmware)), list, firmware, false); err != ErrIncompatible {
		t.Errorf("missing target package: %v", err)
	}
	for _, name := range []string{"/etc/profile", "./etc/profile", "etc//profile", "etc/../etc/profile", "etc/bad\\path", "etc/capybara/capybara.db", "etc/uci-defaults/10_disable_services"} {
		check(config, tar.Header{Name: name, Mode: 0644})
	}
	for _, h := range []tar.Header{
		{Typeflag: tar.TypeSymlink, Linkname: "x", Mode: 0600},
		{Typeflag: tar.TypeLink, Linkname: "etc/config/system", Mode: 0600},
		{Typeflag: tar.TypeDir, Mode: 0755}, {Typeflag: tar.TypeFifo, Mode: 0644},
		{Mode: 04755}, {Mode: 02755}, {Mode: 01755}, {Mode: 0666}, {Mode: 0644, Uid: 123},
		{Mode: 0644, PAXRecords: map[string]string{"x.test": "extra"}, Format: tar.FormatPAX},
	} {
		h.Name = "etc/profile"
		check(config, h)
	}
}

func TestExistingLinks(t *testing.T) {
	for _, kind := range []string{"parent", "file", "hard"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			dest := filepath.Join(root, config.Name)
			if kind == "parent" {
				dest = filepath.Dir(dest)
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(root, "other")
			if err := os.WriteFile(other, []byte("unchanged"), 0600); err != nil {
				t.Fatal(err)
			}
			link := os.Symlink
			if kind == "hard" {
				link = os.Link
			}
			if err := link(other, dest); err != nil {
				t.Fatal(err)
			}
			data := compress(t, rawTar(t, config), comment(firmware))
			if _, _, err := prepareAt(root, data, list, firmware, false); err != ErrInvalid {
				t.Fatal(err)
			}
		})
	}
}

func TestArchiveBoundaries(t *testing.T) {
	raw := rawTar(t, config)
	meta := comment(firmware)
	good := compress(t, raw, meta)
	crc := bytes.Clone(good)
	crc[len(crc)-8] ^= 1
	for _, bad := range [][]byte{
		nil, good[:len(good)-4], crc, append(bytes.Clone(good), good...), append(bytes.Clone(good), 0),
		compress(t, raw[:len(raw)-512], meta), compress(t, append(bytes.Clone(raw), raw...), meta),
	} {
		if _, _, err := Prepare(bad, list, firmware, false); err != ErrInvalid {
			t.Errorf("invalid stream len %d, err %v", len(bad), err)
		}
	}
	// 即使额外字节都是可高度压缩的填充, 仍对整个解压流限长.
	oversized := make([]byte, MaxBytes+1)
	copy(oversized, raw)
	for _, bad := range [][]byte{oversized, compress(t, oversized, meta)} {
		if _, _, err := Prepare(bad, list, firmware, false); err != ErrTooLarge {
			t.Fatalf("size: %v", err)
		}
	}
}
