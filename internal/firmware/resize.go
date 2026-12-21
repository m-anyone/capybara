package firmware

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	errResizeLayout problem = "当前磁盘布局或 sysupgrade 流程与自动扩容要求不符, 请核对后重试"
	errResizeCheck  problem = "固件根文件系统扩容演练失败, 请检查 ext4 和临时空间后重试"
)

type resizePlan struct {
	rootImage
	tools [sha256.Size]byte
}

// 工具目录和镜像一起保存在本次下载的私有目录. 确认安装时核对工具和动态库.
func toolDigest(dir string) ([sha256.Size]byte, error) {
	h := sha256.New()
	err := filepath.WalkDir(filepath.Join(dir, "tools"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %d %d\n", path, info.Mode(), info.Size())
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			io.WriteString(h, target)
			return err
		}
		if !info.Mode().IsRegular() {
			return os.ErrInvalid
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(h, f)
		return err
	})
	return [sha256.Size]byte(h.Sum(nil)), err
}

// 在临时文件上完整演练同一组 e2fsprogs 操作, 比对超级块. 失败时仍在旧系统上.
func (c *Client) prepareResize(ctx context.Context, image Image) (*resizePlan, error) {
	dir, fs := filepath.Dir(image.path), image.device.root
	tmp, err := os.CreateTemp(dir, "root-*.ext4")
	if err != nil {
		return nil, errStorage
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	part, err := extractRoot(ctx, image.path, fs, tmp)
	if err != nil || part.Bytes == fs.Bytes {
		return nil, err
	}
	if fs.Bytes/fs.BlockSize > math.MaxUint32 || !c.resizeSupported() {
		return nil, errResizeLayout
	}
	if !enoughSpace(dir, 32<<20) {
		return nil, errSpace
	}
	if err := c.prepareResizeTools(ctx, dir); err != nil {
		return nil, err
	}
	// 与实际分区一样提供可增长空间. tmpfs 的稀疏文件只占用实际写入的页.
	if err := tmp.Truncate(int64(fs.Sectors * 512)); err != nil {
		return nil, errSpace
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	tools := filepath.Join(dir, "tools")
	run := func(tool string, args ...string) error {
		cmd := exec.CommandContext(ctx, filepath.Join(tools, "usr/sbin", tool), args...)
		cmd.Env = []string{"LC_ALL=C", "LD_LIBRARY_PATH=" + tools + "/lib:" + tools + "/usr/lib"}
		err := c.run(cmd)
		// e2fsck 返回 1 表示自动修正了文件系统元数据, 随后还会进行只读检查.
		var exit *exec.ExitError
		if tool == "e2fsck" && args[0] == "-fp" && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil
		}
		return err
	}
	name := tmp.Name()
	if run("e2fsck", "-fp", name) != nil ||
		run("resize2fs", name, strconv.FormatUint(fs.Bytes/fs.BlockSize, 10)) != nil ||
		run("e2fsck", "-fp", name) != nil || run("e2fsck", "-fn", name) != nil {
		return nil, errResizeCheck
	}
	if size, block, err := readExt4(tmp); err != nil || size != fs.Bytes || block != fs.BlockSize {
		return nil, errResizeCheck
	}
	digest, err := toolDigest(dir)
	if err != nil {
		return nil, errResizeTools
	}
	return &resizePlan{rootImage: part, tools: digest}, nil
}

// 限定到 OpenWrt 将 /tmp 带入内存盘, 按分区写入并在写入后拷贝配置的升级流程.
func (c *Client) resizeSupported() bool {
	for path, need := range map[string][]string{
		"/sbin/sysupgrade":         {"COMMAND=/lib/upgrade/do_stage2", "SAVE_PARTITIONS=1"},
		"/lib/upgrade/common.sh":   {"RAM_ROOT=/tmp/root"},
		"/lib/upgrade/stage2":      {"switch_to_ramfs", "move $2/tmp /tmp", "/lib/upgrade/*.sh"},
		"/lib/upgrade/do_stage2":   {"include /lib/upgrade", `platform_do_upgrade "$IMAGE"`, "platform_copy_config"},
		"/lib/upgrade/platform.sh": {"platform_do_upgrade()", "UPGRADE_OPT_SAVE_PARTITIONS", "platform_do_upgrade_efi_system_partition"},
	} {
		body, err := os.ReadFile(filepath.Join(c.root, path))
		if err != nil {
			return false
		}
		for _, token := range need {
			if !strings.Contains(string(body), token) {
				return false
			}
		}
	}
	return true
}
