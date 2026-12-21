package firmware

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"capybara/internal/layout"
)

//go:embed resize_stage.sh
var resizeScript string

var stageName = regexp.MustCompile(`^capybara-firmware-[0-9]+$`)

// 固定目录内用硬链接原子发布完整脚本, 使中断恢复能按 inode 识别自己的文件.
func resizePaths(dir string) (string, string) {
	return filepath.Join(dir, "resize"), filepath.Join(filepath.Dir(dir), "root/lib/upgrade", "zz-"+filepath.Base(dir)+".sh")
}

func unlinkResize(dir string) {
	src, dst := resizePaths(dir)
	original, err := os.Lstat(src)
	current, dstErr := os.Lstat(dst)
	if err == nil && dstErr == nil && original.Mode().IsRegular() && os.SameFile(original, current) {
		os.Remove(dst)
	}
}

func (c *Client) stageResize(image Image) error {
	p := image.resize
	if p == nil {
		return nil
	}
	fs, dir := image.device.root, filepath.Dir(image.path)
	name := filepath.Base(dir)
	if !stageName.MatchString(name) || image.path != filepath.Join(c.root, "tmp", name, "firmware.bin") ||
		fs.BlockSize == 0 || p.BlockSize != fs.BlockSize || fs.Bytes <= p.Bytes || fs.Bytes > fs.Sectors*512 ||
		p.Start != fs.Start || p.Sectors > fs.Sectors || !c.resizeSupported() {
		return errResizeLayout
	}
	if digest, err := toolDigest(dir); err != nil || digest != p.tools {
		return errResizeTools
	}
	// sysupgrade 自己创建内存盘的其余目录. 共享前缀必须由 root 持有且逐级为真实目录.
	parent := filepath.Dir(dir)
	for _, sub := range []string{"root", "lib", "upgrade"} {
		parent = filepath.Join(parent, sub)
		if err := os.Mkdir(parent, 0755); err != nil && !os.IsExist(err) || !layout.TrustedDir(parent) {
			return errStorage
		}
	}
	// 这些参数仅来自本机的固定路径, 设备号, 数字与摘要.
	script := fmt.Sprintf("cb_image=/tmp/%s/firmware.bin\ncb_dev=%s\ncb_id=%s\ncb_start=%d\ncb_sectors=%d\ncb_count=%d\ncb_digest=%s\ncb_blocks=%d\n",
		name, fs.Device, fs.MajorMinor, fs.Start, fs.Sectors, p.Sectors, p.Digest, fs.Bytes/fs.BlockSize) + resizeScript
	src, dst := resizePaths(dir)
	f, err := os.OpenFile(src, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errStorage
	}
	_, err = f.WriteString(script)
	if f.Close() != nil || err != nil || os.Link(src, dst) != nil {
		return errStorage
	}
	return nil
}
