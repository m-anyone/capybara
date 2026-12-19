package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const (
	installed      = "/usr/bin/capybara"
	stagingPrefix  = ".capybara-update-"
	downloadPrefix = stagingPrefix + "v1-"
)

var errInstall = errors.New("update: service installation unavailable")

// Program 由单个更新任务管理. 下载与切换分开, 只有显式确认后才通知主进程收尾.
type Program struct {
	client  *Client
	path    string
	staged  string
	release Release
	payload [sha256.Size]byte
	restart chan struct{}
}

func NewProgram() *Program {
	return &Program{client: NewClient(), path: installed, restart: make(chan struct{})}
}

func (p *Program) Supported() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "arm64" && running(p.path)
}

func running(path string) bool {
	file, err := os.Lstat(path)
	if err != nil || !file.Mode().IsRegular() || file.Mode().Perm()&0022 != 0 ||
		file.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return false
	}
	self, err := os.Stat("/proc/self/exe")
	return err == nil && os.SameFile(file, self)
}

func (p *Program) Discard() {
	if p.staged != "" {
		_ = os.Remove(p.staged)
		p.staged = ""
	}
}

func (p *Program) Latest(ctx context.Context) (Release, error) {
	p.Discard()
	return p.client.Latest(ctx)
}

func (p *Program) Download(ctx context.Context, r Release, progress func(int64)) error {
	if !p.Supported() {
		return errInstall
	}
	return p.stage(ctx, r, progress)
}

func (p *Program) stage(ctx context.Context, r Release, progress func(int64)) (err error) {
	p.Discard()
	// 与当前程序同目录, 保证新服务就绪后可以原子替换. 校验完成前文件保持 0600.
	file, err := os.CreateTemp(filepath.Dir(p.path), downloadPrefix+"*")
	if err != nil {
		return ErrStorage
	}
	defer func() {
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	// Release 摘要对应整个压缩包. 另行保留解出程序的摘要供重启时核对.
	hash := sha256.New()
	err = p.client.Download(ctx, r, io.MultiWriter(file, hash), progress)
	if err == nil && (file.Chmod(0755) != nil || file.Sync() != nil) {
		err = ErrStorage
	}
	if closeErr := file.Close(); err != nil {
		return err
	} else if closeErr != nil {
		return ErrStorage
	}
	p.staged = file.Name()
	p.release = r
	copy(p.payload[:], hash.Sum(nil))
	return nil
}

// 即使下载后等待了很久, 重启前仍要重新验证本地内容, 以及目标系统能否执行这个版本.
func (p *Program) verify(ctx context.Context, r Release) error {
	if r != p.release {
		return ErrVerification
	}
	f, err := os.OpenFile(p.staged, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ErrVerification
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm() != 0755 || stat.Size() > maxBinary ||
		stat.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || stat.Sys().(*syscall.Stat_t).Nlink != 1 {
		return ErrVerification
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(f, stat.Size()+1)); err != nil || !bytes.Equal(hash.Sum(nil), p.payload[:]) {
		return ErrVerification
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, p.staged, "version").Output()
	if err != nil || string(out) != r.Version+"\n" {
		return ErrVerification
	}
	return nil
}

func (p *Program) Restart(ctx context.Context, r Release) error {
	if !p.Supported() {
		return errInstall
	}
	if err := p.verify(ctx, r); err != nil {
		p.Discard()
		return err
	}
	close(p.restart)
	return nil
}

func (p *Program) Restarting() <-chan struct{} { return p.restart }
