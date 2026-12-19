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
	client      *Client
	path        string
	database    string
	probeVolume func(string) (volume, error)
	staged      string
	release     Release
	payload     [sha256.Size]byte
	restart     chan struct{}
}

func NewProgram(database string) *Program {
	return &Program{
		client: NewClient(), path: installed, database: database,
		probeVolume: readVolume, restart: make(chan struct{}),
	}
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

func (p *Program) Discard() error {
	if p.staged != "" {
		// 清理失败时保留路径, 以便下次检查更新时重试.
		if err := discard(p.staged); err != nil {
			return ErrStorage
		}
		p.staged = ""
	}
	return nil
}

func (p *Program) Latest(ctx context.Context) (Release, error) {
	if err := p.Discard(); err != nil {
		return Release{}, err
	}
	return p.client.Latest(ctx)
}

func (p *Program) Download(ctx context.Context, r Release, progress func(int64)) error {
	if !p.Supported() {
		return errInstall
	}
	return p.stage(ctx, r, progress)
}

func (p *Program) stage(ctx context.Context, r Release, progress func(int64)) error {
	if err := p.Discard(); err != nil {
		return err
	}
	// Release 摘要对应整个压缩包. 另行保留解出程序的摘要供重启时核对.
	var file *os.File
	var binarySize int64
	hash := sha256.New()
	err := p.client.Download(ctx, r, func(size int64) (io.Writer, error) {
		binarySize = size
		if err := p.checkSpace(size); err != nil {
			return nil, err
		}
		// 与当前程序同目录, 保证新服务就绪后可以原子替换. 校验完成前文件保持 0600.
		var err error
		file, err = os.CreateTemp(filepath.Dir(p.path), downloadPrefix+"*")
		if err != nil {
			return nil, p.writeFailure(size)
		}
		return io.MultiWriter(file, hash), nil
	}, progress)
	if file == nil {
		return err
	}
	if err == nil && (file.Chmod(0755) != nil || file.Sync() != nil) {
		err = ErrStorage
	}
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = ErrStorage
	}
	// 慢速下载期间可能有其他系统写入. 文件同步后再次确认还留有快照和运行空间.
	if err == nil {
		err = p.checkSpace(0)
	}
	p.staged = file.Name()
	if err != nil {
		if p.Discard() != nil {
			return ErrStorage
		}
		if err == ErrStorage {
			return p.writeFailure(binarySize)
		}
		return err
	}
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
	return p.confirm(ctx, r)
}

// 检查通过后才通知主进程停止 HTTP. 确认前其他任务可能已占用下载时可用的空间.
func (p *Program) confirm(ctx context.Context, r Release) error {
	err := p.verify(ctx, r)
	if err == nil {
		err = p.checkSpace(0)
	}
	if err != nil {
		return errors.Join(err, p.Discard())
	}
	close(p.restart)
	return nil
}

func (p *Program) Restarting() <-chan struct{} { return p.restart }
