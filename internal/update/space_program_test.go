package update

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testBlock int64 = 4096

// 真实 tar.gz 和版本命令, 仅替换网络与磁盘余量. 让压缩包远小于程序, 检查预算依据.
func spaceFixture(t *testing.T) (*Program, Release, int64) {
	t.Helper()
	binary := "#!/bin/sh\n[ \"$1\" = version ] || exit 1\necho 1.12.3\n" + strings.Repeat("# payload\n", 8192)
	asset := packageAsset(t, binary, "capybara")
	r := Release{Version: "1.12.3", Size: int64(len(asset)), digest: sha256.Sum256([]byte(asset))}
	p := NewProgram(filepath.Join(t.TempDir(), "state.db"))
	p.path = filepath.Join(t.TempDir(), "capybara")
	trialFile(t, p.path, "old")
	trialFile(t, p.database, "data")
	t.Cleanup(func() {
		if err := p.Discard(); err != nil {
			t.Error(err)
		}
	})
	p.client.http.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response(200, asset), nil
	})
	return p, r, int64(len(binary))
}

func checkOldService(t *testing.T, p *Program) {
	t.Helper()
	select {
	case <-p.Restarting():
		t.Fatal("insufficient space triggered shutdown")
	default:
	}
	checkTrialFile(t, p.path, "old")
	checkTrialFile(t, p.database, "data")
	entries, err := os.ReadDir(filepath.Dir(p.path))
	if err != nil || len(entries) != 1 || p.staged != "" {
		t.Fatal("candidate left behind", entries, err, p.staged)
	}
}

func TestSpaceBeforeExtraction(t *testing.T) {
	p, r, size := spaceFixture(t)
	const available = systemReserve + 3*testBlock
	if r.Size >= testBlock || size <= testBlock {
		t.Fatal("ineffective fixture")
	}
	p.probeVolume = func(string) (volume, error) {
		checkOldService(t, p)
		return volume{device: 1, block: testBlock, available: available}, nil
	}
	err := p.stage(t.Context(), r, nil)
	rounded := (size + testBlock - 1) / testBlock * testBlock
	expectSpace(t, err, "shared", systemReserve+rounded+2*testBlock, available)
	checkOldService(t, p)
}

func TestSpaceDropsDuringDownload(t *testing.T) {
	p, r, _ := spaceFixture(t)
	p.probeVolume = func(string) (volume, error) {
		files, err := os.ReadDir(filepath.Dir(p.path))
		if err != nil {
			return volume{}, err
		}
		free := systemReserve * 2
		if len(files) > 1 {
			free = systemReserve
		}
		return volume{device: 1, block: testBlock, available: free}, nil
	}
	err := p.stage(t.Context(), r, nil)
	expectSpace(t, err, "shared", systemReserve+2*testBlock, systemReserve)
	checkOldService(t, p)
}

func TestSpaceBeforeRestartAndRetry(t *testing.T) {
	p, r, _ := spaceFixture(t)
	free := systemReserve * 2
	p.probeVolume = func(string) (volume, error) {
		return volume{device: 1, block: testBlock, available: free}, nil
	}
	if err := p.stage(t.Context(), r, nil); err != nil {
		t.Fatal(err)
	}
	// 等待确认期间磁盘余量降低且数据库增长. 重启前需要重新获取这两项数据.
	free = systemReserve + 2*testBlock
	trialFile(t, p.database+"-wal", strings.Repeat("a", int(testBlock)))
	err := p.confirm(t.Context(), r)
	expectSpace(t, err, "shared", systemReserve+4*testBlock, free)
	checkOldService(t, p)
	free = systemReserve * 2
	if err := p.stage(t.Context(), r, nil); err != nil {
		t.Fatal(err)
	}
	free = systemReserve + 4*testBlock
	if err := p.confirm(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Restarting():
	default:
		t.Fatal("expected restart after freeing space")
	}
}

func TestUpdateCleanupRetry(t *testing.T) {
	p, r, _ := spaceFixture(t)
	if err := p.stage(t.Context(), r, nil); err != nil {
		t.Fatal(err)
	}
	// 临时目录中的同名非空目录模拟系统拒绝清理. 重试前保持原路径, 避免堆积下载文件.
	staged := p.staged
	saved := staged + ".saved"
	if err := os.Rename(staged, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(staged, 0700); err != nil {
		t.Fatal(err)
	}
	trialFile(t, filepath.Join(staged, "busy"), "busy")
	if _, err := p.Latest(t.Context()); !errors.Is(err, ErrStorage) || p.staged != staged {
		t.Fatal("cleanup failure was lost", err, p.staged)
	}
	if err := os.Rename(staged, staged+".busy"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, staged); err != nil {
		t.Fatal(err)
	}
	if err := p.Discard(); err != nil || p.staged != "" || !absent(staged) {
		t.Fatal("cleanup retry", err, p.staged)
	}
	checkTrialFile(t, p.path, "old")
}
