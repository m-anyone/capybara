package proxy

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"testing"
)

func TestProxyPackageLimits(t *testing.T) {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	payload := []byte("verified executable")
	gz.Write(payload)
	gz.Close()
	data := b.Bytes()
	r := release{int64(len(payload)), digestOf(payload)}
	for _, test := range []struct {
		input  []byte
		size   int64
		digest string
		valid  bool
	}{
		{data, r.size, r.digest, true}, {data[:len(data)-1], r.size, r.digest, false}, {append(bytes.Clone(data), 42), r.size, r.digest, false},
		{data, r.size - 1, r.digest, false}, {data, r.size + 1, r.digest, false}, {data, r.size, "different", false},
	} {
		var out bytes.Buffer
		err := unpack(bytes.NewReader(test.input), &out, int64(len(data)), digestOf(data), release{test.size, test.digest})
		if test.valid && (err != nil || !bytes.Equal(out.Bytes(), payload)) || !test.valid && !errors.Is(err, ErrPackage) {
			t.Fatal(test.size, err)
		}
	}
}
func TestProxyRelease(t *testing.T) {
	path := os.Getenv("CAPYBARA_TEST_ARM64_MIHOMO_GZ")
	if path == "" {
		t.Skip("设置 CAPYBARA_TEST_ARM64_MIHOMO_GZ 核验 ARM64 安装包")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unpack(f, io.Discard, UploadSize, archiveDigest, releases[recommended]); err != nil {
		t.Fatal(err)
	}
}

func TestProxyPreserveExistingFiles(t *testing.T) {
	for _, name := range []string{"mihomo", "mihomo-" + recommended} {
		t.Run(name, func(t *testing.T) {
			m := isolated(t)
			if err := directory(m.root); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(m.path(name), []byte("local"), 0700); err != nil {
				t.Fatal(err)
			}
			q := Command{Action: "install", Revision: snapshotState(t, m).Service.Revision}
			if err := m.Execute(t.Context(), q, nil, nil); !errors.Is(err, ErrConflict) || m.Pending() {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(m.path(name)); err != nil || string(got) != "local" {
				t.Fatal(err)
			}
		})
	}
}
