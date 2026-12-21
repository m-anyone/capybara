package firmware

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	errResizeTools   problem = "准备 ext4 扩容工具失败, 请检查 OpenWrt 官方软件源和临时空间后重试"
	errResizeMissing problem = "请先在 OpenWrt 中安装 resize2fs 和 e2fsprogs, 再重新检查更新"
)

// install_bin 根据本机工具解析依赖. 它为动态库创建的绝对链接指向原系统,
// 切到内存盘前将链接实体化, 让扩容演练和实际执行使用同一份文件.
const copyResizeTools = `
. /lib/upgrade/common.sh
RAM_ROOT="$1"
shift
mkdir -p "$RAM_ROOT/usr/sbin" || exit 1
for tool in "$@"; do
	install_bin "$tool"
	dst="$RAM_ROOT/usr/sbin/${tool##*/}"
	if [ ! -f "$dst" ] || [ -L "$dst" ]; then
		cp -L "$tool" "$dst.bin" && mv -f "$dst.bin" "$dst" || exit 1
	fi
done
for link in "$RAM_ROOT"/lib/* "$RAM_ROOT"/usr/lib/*; do
	[ -L "$link" ] || continue
	cp -L "$link" "$link.bin" && mv -f "$link.bin" "$link" || exit 1
done`

func (c *Client) prepareResizeTools(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tools := filepath.Join(dir, "tools")
	if !privateDir(dir) || os.Mkdir(tools, 0700) != nil {
		return errStorage
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var cmd *exec.Cmd
	resize, check := c.resizeBinary("resize2fs"), c.resizeBinary("e2fsck")
	switch {
	case resize != "" && check != "":
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", copyResizeTools, "resize-tools", tools, resize, check)
	case c.executable(apk):
		if !c.stageResizeFeeds(tools) {
			return errResizeTools
		}
		// 临时软件包库跟随固件工作目录清理, 正式系统的已装包清单保持原样.
		cmd = exec.CommandContext(ctx, apk, "--root", tools, "--no-cache", "--no-scripts", "--initdb", "add", "resize2fs")
	default:
		return errResizeMissing
	}
	cmd.Dir = tools
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	err := c.run(cmd)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errResizeTools
	}
	for _, name := range []string{"resize2fs", "e2fsck"} {
		info, err := os.Lstat(filepath.Join(tools, "usr/sbin", name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0022 != 0 {
			return errResizeTools
		}
	}
	return nil
}

func (c *Client) resizeBinary(name string) string {
	for _, base := range []string{"/usr/sbin/", "/sbin/"} {
		if c.executable(base + name) {
			return base + name
		}
	}
	return ""
}

var releaseFeed = regexp.MustCompile(`^https://downloads\.openwrt\.org/releases/([0-9]{2}\.[0-9]{2})\.[0-9]+/(packages|targets)/[A-Za-z0-9_./+-]+/packages\.adb$`)

// 仅复制当前正式分支的官方索引和发布公钥. apk 负责验证索引签名及软件包内容.
func (c *Client) stageResizeFeeds(tools string) bool {
	stage := func(name string) []byte {
		src := filepath.Join(c.root, "etc/apk", name)
		info, err := os.Lstat(src)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() <= 0 || info.Size() > 128<<10 {
			return nil
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return nil
		}
		dst := filepath.Join(tools, "etc/apk", name)
		if os.MkdirAll(filepath.Dir(dst), 0700) != nil || os.WriteFile(dst, data, 0600) != nil {
			return nil
		}
		return data
	}
	branch := ""
	for line := range strings.Lines(string(stage("repositories.d/distfeeds.list"))) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := releaseFeed.FindStringSubmatch(line)
		if m == nil || strings.Contains(line, "..") || branch != "" && branch != m[1] {
			return false
		}
		branch = m[1]
	}
	return branch != "" && stage("arch") != nil && stage("keys/openwrt-"+branch+".pem") != nil
}
