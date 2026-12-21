package update

import (
	"context"
	"os"
	"strconv"
	"syscall"

	"capybara/internal/layout"
)

// 先启动候选文件, 原程序仍留在 procd 使用的固定位置. exec 保留 PID, 启动参数和日志管道.
func (p *Program) Exec(ctx context.Context, snapshot func(context.Context, *os.File) error) error {
	if !p.Supported() || p.staged == "" {
		return errInstall
	}
	t := trial(p.staged, p.path, p.database)
	t.entry = layout.Bin
	t.cleanupPair = p.files
	err := t.launch(ctx, snapshot)
	p.files = t.cleanupPair
	return err
}

func (t *Trial) launch(ctx context.Context, snapshot func(context.Context, *os.File) error) error {
	original, err := os.Stat("/proc/self/exe")
	if err != nil || t.candidate.id.Digest == "" || t.candidate.id.Mode != 0755 || t.candidate.check() != nil || t.receipt.verify() != nil {
		return ErrVerification
	}
	t.original = cleanupFile{t.target, identify(original)}
	if !t.originalInstalled() {
		return ErrVerification
	}
	if err := t.createSnapshot(ctx, snapshot); err != nil {
		return ErrStorage
	}
	// 停机和生成快照可能耗时. 在交接点重新核对内容, 直接执行同一个打开的程序.
	f, err := t.candidate.verified()
	if err != nil || !t.originalInstalled() || t.receipt.check() != nil || t.marker.check() != nil {
		if f != nil {
			f.Close()
		}
		return ErrVerification
	}
	defer f.Close()
	return syscall.Exec("/proc/self/fd/"+strconv.Itoa(int(f.Fd())), os.Args, append(os.Environ(), trialKey+"=1"))
}

func (t *Trial) createSnapshot(ctx context.Context, snapshot func(context.Context, *os.File) error) error {
	f, err := os.OpenFile(t.snapshot, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	t.marker, err = trackOpen(f, "")
	if err != nil {
		return err
	}
	if err := t.save(t.receipt.path); err != nil {
		return err
	}
	if err := snapshot(ctx, f); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	digest, err := hashFile(f, info.Size())
	if err != nil {
		return err
	}
	t.marker, err = trackOpen(f, digest)
	if err != nil {
		return err
	}
	if err := t.marker.check(); err != nil {
		return err
	}
	return t.save(t.receipt.path)
}
