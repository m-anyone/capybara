package proxy

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"capybara/internal/atomicfile"
	"golang.org/x/sys/unix"
)

// 只接受已验证的官方 Linux ARM64 构建. 升级时保留上个版本的摘要以支持离线回滚.
const (
	recommended         = "v1.19.35"
	downloadURL         = "https://github.com/MetaCubeX/mihomo/releases/download/" + recommended + "/mihomo-linux-arm64-" + recommended + ".gz"
	UploadSize    int64 = 20698645
	archiveDigest       = "c905e5b269be631c0b0335ea23e26693d168f01ffc6bedcd818f6e7fa86fcf94"
)

type release struct {
	size   int64
	digest string
}

var releases = map[string]release{
	recommended: {57344126, "482a2c247334e892356598d956d492067d100cc7cc874145b0e0c96e4529db13"},
}
var ErrPackage = errors.New("内核校验失败, 请使用下载链接对应的原始 .gz 文件")

func knownVersion(v string) bool { _, ok := releases[v]; return ok }

func (m *Manager) versionPath(version string) string { return m.path("mihomo-" + version) }

// 安装准备失败时只清理本次创建的内核. 日志落盘前确认新增文件名可用.
func (m *Manager) checkInstallPaths(c Config) error {
	if c.Version == "" {
		if _, err := os.Lstat(m.path("mihomo")); !errors.Is(err, fs.ErrNotExist) {
			return ErrConflict
		}
	}
	if c.Version != recommended && c.Previous != recommended {
		if _, err := os.Lstat(m.versionPath(recommended)); !errors.Is(err, fs.ErrNotExist) {
			return ErrConflict
		}
	}
	return nil
}

type verifiedBinary struct {
	version      string
	dev, ino     uint64
	ctime, mtime unix.Timespec
	size         int64
	mode         uint32
}

// 单次配置保存可涉及多个文件. 只在管理进程的写锁内复用同一个文件的校验结果,
// 避免每次修改单台设备都从闪存读取整个内核. inode, 元数据或内容变化后重新校验.
func (m *Manager) verifyActive(path, version string) error {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return ErrStorage
	}
	key := verifiedBinary{version, uint64(st.Dev), st.Ino, st.Ctim, st.Mtim, st.Size, uint32(st.Mode)}
	if key == m.verified {
		return nil
	}
	if err := verifyBinary(path, version); err != nil {
		return err
	}
	m.verified = key
	return nil
}

func verifyBinary(path, version string) error {
	want, ok := releases[version]
	if !ok {
		return ErrConflict
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != want.size || st.Mode().Perm()&0122 != 0100 {
		return ErrConflict
	}
	f, err := os.Open(path)
	if err != nil {
		return ErrStorage
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ErrStorage
	}
	if hex.EncodeToString(h.Sum(nil)) != want.digest {
		return ErrConflict
	}
	return nil
}

// 下载, 手动上传使用相同的输入上限和双重校验, gzip 数据与可执行文件都要匹配.
func unpack(input io.Reader, out io.Writer, limit int64, digest string, want release) error {
	compressed, plain := sha256.New(), sha256.New()
	src := &io.LimitedReader{R: input, N: limit + 1}
	gz, err := gzip.NewReader(io.TeeReader(src, compressed))
	if err != nil {
		return ErrPackage
	}
	n, err := io.Copy(io.MultiWriter(out, plain), io.LimitReader(gz, want.size+1))
	if errors.Is(err, unix.ENOSPC) {
		return ErrStorage
	}
	if gz.Close() != nil || err != nil || n != want.size || src.N != 1 || hex.EncodeToString(compressed.Sum(nil)) != digest || hex.EncodeToString(plain.Sum(nil)) != want.digest {
		return ErrPackage
	}
	return nil
}

type downloadReader struct {
	io.Reader
	count  int64
	report func(string)
}

func (r *downloadReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	last := r.count * 100 / UploadSize
	r.count += int64(n)
	if next := r.count * 100 / UploadSize; next > last {
		r.report(fmt.Sprintf("正在下载 Mihomo, %d%%", next))
	}
	return n, err
}

func download(ctx context.Context) (io.ReadCloser, error) {
	client := &http.Client{Timeout: 150 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		host := req.URL.Hostname()
		if len(via) > 4 || req.URL.Scheme != "https" || !(host == "github.com" || strings.HasSuffix(host, ".githubusercontent.com")) {
			return ErrPackage
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, ErrPackage
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err == nil {
		if res.StatusCode == 200 && (res.ContentLength < 0 || res.ContentLength == UploadSize) {
			return res.Body, nil
		}
		res.Body.Close()
	}
	return nil, errors.New("下载 Mihomo 失败, 请检查网络或手动上传")
}

func (m *Manager) stage(ctx context.Context, input io.Reader, report func(string), tmp string) error {
	if runtime.GOOS != "linux" || runtime.GOARCH != "arm64" {
		return errors.New("该内核适用于 Linux ARM64 路由器")
	}
	if err := directory(m.root); err != nil {
		return err
	}
	target := m.versionPath(recommended)

	if err := verifyBinary(target, recommended); err == nil {
		if input == nil {
			return nil
		}
		return unpack(input, io.Discard, UploadSize, archiveDigest, releases[recommended])
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var st unix.Statfs_t
	if unix.Statfs(m.root, &st) != nil || uint64(st.Bavail)*uint64(st.Bsize) < uint64(releases[recommended].size)+(4<<20) {
		return errors.New("代理安装目录可用空间不足, 请至少预留 60 MiB")
	}
	if input == nil {
		report("正在连接 Mihomo 官方下载地址")
		body, err := download(ctx)
		if err != nil {
			return err
		}
		defer body.Close()
		input = &downloadReader{Reader: body, report: report}
	} else {
		report("正在校验上传的内核")
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return ErrStorage
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := unpack(input, f, UploadSize, archiveDigest, releases[recommended]); err != nil {
		return err
	}

	if f.Chmod(0700) != nil || f.Sync() != nil || f.Close() != nil {
		return ErrStorage
	}
	if err := atomicfile.RenameNew(f.Name(), target); err != nil {
		return ErrConflict
	}
	if syncDir(m.root) != nil {
		return ErrStorage
	}
	return nil
}
