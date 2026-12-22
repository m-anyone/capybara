package proxy

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"runtime"
	"testing"
	"time"
)

func testKernelPackage(t *testing.T) (kernelPackage, []byte, []byte) {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	payload := []byte("verified executable")
	if _, err := gz.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	pkg := kernelPackage{release{int64(len(data)), digestOf(data)}, release{int64(len(payload)), digestOf(payload)}}
	return pkg, data, payload
}

func TestProxyPackageLimits(t *testing.T) {
	pkg, data, payload := testKernelPackage(t)
	r := pkg.binary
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
		pkg.binary = release{test.size, test.digest}
		err := pkg.unpack(bytes.NewReader(test.input), &out)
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
	if err := officialPackage.unpack(f, io.Discard); err != nil {
		t.Fatal(err)
	}
}

// 在 Linux ARM64 调试机上走真实下载和落盘流程, 文件保存在测试私有目录.
func TestProxyDownloadRelease(t *testing.T) {
	if os.Getenv("CAPYBARA_TEST_MIHOMO_DOWNLOAD") != "1" || runtime.GOOS != "linux" || runtime.GOARCH != "arm64" {
		t.Skip("在 Linux ARM64 上设置 CAPYBARA_TEST_MIHOMO_DOWNLOAD=1 核验官方在线安装包")
	}
	m := isolated(t)
	start := time.Now()
	report := func(message string) { t.Log(time.Since(start).Round(time.Second), message) }
	if err := m.stage(t.Context(), nil, report, m.path(".kernel-test")); err != nil {
		t.Fatal(err)
	}
	if err := verifyBinary(m.versionPath(recommended), recommended); err != nil {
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
