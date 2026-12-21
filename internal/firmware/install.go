package firmware

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const errTrafficBackup problem = "保存流量统计失败, 请检查 nlbwmon 服务和存储空间后重试"

// 仅在用户确认后制作最新的配置快照. 服务端在整个过程中独占配置和重启锁.
func (c *Client) Install(ctx context.Context, d Device, image Image) error {
	if image.lock == nil || d != image.device || !newer(d.Current, image.Version) {
		return errChanged
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	if err := c.confirm(ctx, d); err != nil {
		return err
	}
	dir := filepath.Dir(image.path)
	if !privateDir(dir) {
		return errStorage
	}
	if _, err := os.Lstat(filepath.Join(c.root, "/tmp/sysupgrade.tgz")); !os.IsNotExist(err) {
		return errBusy
	}
	// armsr 在第二阶段解开 EFI 系统分区, 为默认的 128 MiB 分区预留临时空间.
	var reserve int64
	if strings.HasPrefix(d.target, "armsr/") {
		reserve = 128 << 20
	}
	if !enoughSpace(dir, reserve) {
		return errSpace
	}
	// 在制作备份前重算已下载文件的摘要, 防止等待确认期间被替换.
	check := image
	if check.measure() != nil || check.Size != image.Size || check.digest != image.digest {
		return errVerify
	}
	if err := c.run(exec.CommandContext(ctx, sysupgrade, "-T", image.path)); err != nil {
		return errVerify
	}
	// nlbwmon 提交可能替换当天的文件, 在原生备份和记录文件属性之前完成.
	if c.SaveTraffic != nil && c.SaveTraffic(ctx) != nil {
		return errTrafficBackup
	}
	native := filepath.Join(dir, "openwrt.tar.gz")
	if err := c.run(exec.CommandContext(ctx, sysupgrade, "-b", native)); err != nil {
		return errBackup
	}
	backup, err := buildBackup(ctx, c.root, dir, native, c.snapshot)
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			return errSpace
		}
		return errBackup
	}
	// 原生归档已经合并, 释放它的空间供 sysupgrade -f 复制 /tmp/sysupgrade.tgz.
	os.Remove(native)
	info, err := os.Stat(backup)
	if err != nil || info.Size() == 0 {
		return errBackup
	}
	if !enoughSpace(dir, info.Size()+reserve) {
		return errSpace
	}
	if err := c.confirm(ctx, d); err != nil {
		return err
	}
	if check.measure() != nil || check.Size != image.Size || check.digest != image.digest {
		return errVerify
	}
	return c.handoff(ctx, image, backup)
}

func (c *Client) handoff(ctx context.Context, image Image, backup string) error {
	if err := c.stageResize(image); err != nil {
		return err
	}
	// 原子占用 OpenWrt 约定的备份路径, 保护已有文件, 保证含凭据的副本从创建起仅 root 可读.
	marker := filepath.Join(filepath.Dir(image.path), "handoff")
	file, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errStorage
	}
	defer file.Close()
	target := filepath.Join(c.root, "/tmp/sysupgrade.tgz")
	if err := os.Link(marker, target); err != nil {
		if os.IsExist(err) {
			return errBusy
		}
		return errStorage
	}

	// 接管时 PID 1 从 procd 切换到 upgraded, 随后会终止 ubus 和原服务进程.
	// 即使命令管道先断开, 系统仍需继续使用原固件和备份.
	cmd := exec.CommandContext(ctx, sysupgrade, "-f", backup, image.path)
	cmd.ExtraFiles = []*os.File{image.lock}
	if err := c.run(cmd); err == nil || c.upgrading() {
		return nil
	}
	original, err := file.Stat()
	current, statErr := os.Lstat(target)
	if err == nil && statErr == nil && os.SameFile(original, current) {
		os.Remove(target)
	}
	return errInstall
}

func (c *Client) upgrading() bool {
	exe, err := os.Readlink(filepath.Join(c.root, "/proc/1/exe"))
	return err == nil && filepath.Base(exe) == "upgraded"
}
