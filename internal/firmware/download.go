package firmware

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// owut 根据本机型号, 分区类型及已装软件包请求构建, download 在完成校验后退出.
func (c *Client) Download(ctx context.Context, d Device, version string, progress func(Progress)) (Image, error) {
	if d.NeedsSetup || !newer(d.Current, version) {
		return Image{}, errChanged
	}
	if err := c.confirm(ctx, d); err != nil {
		return Image{}, err
	}
	image, err := c.stage()
	if err != nil {
		return Image{}, err
	}
	// 发布新版本后官方构建队列可能有数百项, 为排队和实际构建一起预留时间.
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	image.Version, image.device = version, d
	err = c.fetch(ctx, image, progress)
	if err == nil {
		err = image.verifyDownload()
	}
	if err == nil && d.root.Bytes != 0 {
		image.resize, err = c.prepareResize(ctx, image)
	}
	if err == nil {
		err = c.confirm(ctx, d)
	}
	if err != nil {
		c.Cleanup(image)
		return Image{}, err
	}
	progress(Progress{Size: image.Size})
	return image, nil
}

func (c *Client) fetch(ctx context.Context, image Image, progress func(Progress)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, owut, "download", "--version-to", image.Version, "--image", image.path)
	var log buildLog
	cmd.Stdout, cmd.Stderr = &log, &log
	cmd.WaitDelay = 5 * time.Second
	// 若卡皮巴拉中断, 已经启动的 owut 继续持有工作目录的锁直到进程退出.
	cmd.ExtraFiles = []*os.File{image.lock}
	done := make(chan error, 1)
	go func() { done <- c.run(cmd) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if log.overloaded {
					return errQueue
				}
				return errDownload
			}
			return nil
		case <-tick.C:
			if !enoughSpace(filepath.Dir(image.path), 0) {
				cancel()
				<-done
				return errSpace
			}
			p := Progress{QueueAhead: log.ahead.Load()}
			if info, err := os.Lstat(image.path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				p = Progress{Size: info.Size()}
			}
			progress(p)
		}
	}
}
