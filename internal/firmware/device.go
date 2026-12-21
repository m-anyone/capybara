package firmware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 读取 owut 实际使用的 UCI 配置. 固件选择只依赖设备和软件包, 设备改名和时区变化独立生效.
const inspectCode = `
let bus = require("ubus").connect(null, 2);
let b = bus.call("system", "board");
let cfg = require("uci").cursor();
let name = "attendedsysupgrade";
let opts = cfg.get_all(name, "owut") || {};
print(sprintf("%J", {
	distribution: b.release.distribution, version: b.release.version, revision: b.release.revision,
	target: b.release.target, board: b.board_name, rootfs: b.rootfs_type, type: b.image_type,
	server: cfg.get_first(name, "server", "url"), options: opts
}));`

func (c *Client) executable(path string) bool {
	fi, err := os.Stat(filepath.Join(c.root, path))
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0111 != 0
}

func (c *Client) Inspect(ctx context.Context) (Device, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", inspectCode)
	var out bytes.Buffer
	cmd.Stdout = &out
	var b struct {
		Distribution, Version, Target, Board, Rootfs, Type, Server string
		Options                                                    map[string]json.RawMessage
	}
	if c.run(cmd) != nil || json.Unmarshal(out.Bytes(), &b) != nil || b.Version == "" || b.Target == "" || b.Board == "" {
		return Device{}, errBoard
	}
	d := Device{
		Current: b.Version, NeedsSetup: !c.executable(owut),
		target: b.Target, board: b.Board, rootfs: b.Rootfs, imageType: b.Type,
	}
	switch {
	case b.Distribution != "OpenWrt" || !stable.MatchString(b.Version) || b.Version[:5] < "24.10":
		d.Unsupported = "在线更新适用于 OpenWrt 24.10 及以上的正式版"
	case b.Rootfs == "" || b.Rootfs == "tmpfs" || !c.executable(sysupgrade):
		d.Unsupported = "需要在支持 sysupgrade 的 OpenWrt 系统上更新"
	case c.customBuild(b.Options) || b.Server != "" && strings.TrimRight(b.Server, "/") != "https://sysupgrade.openwrt.org":
		d.Unsupported = "检测到自定义构建选项, 服务器或软件源, 请在命令行使用 owut 更新"
	case d.NeedsSetup && !c.executable(apk) && !c.executable(opkg):
		d.Unsupported = "缺少 owut, 请检查 apk 或 opkg 软件包管理器"
	case d.target == "armsr/armv8" && d.rootfs == "ext4":
		// 将分区位置和文件系统容量绑定到当前页面及下载快照, 确认时复查.
		fs, err := inspectRootFS(c.root)
		if err != nil {
			d.Unsupported = "无法核实 ext4 根分区的设备和容量, 请检查磁盘布局"
		} else {
			d.root = fs
		}
	}
	// 将构建时的软件包清单绑定到下载及安装确认. 仅在本机保存摘要.
	h := sha256.New()
	h.Write(out.Bytes())
	for _, name := range []string{"/lib/apk/db/installed", "/etc/apk/world", "/usr/lib/opkg/status", owut} {
		f, err := os.Open(filepath.Join(c.root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return Device{}, errBoard
		}
		io.WriteString(h, "\x00"+name+"\x00")
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return Device{}, errBoard
		}
	}
	d.Identity = hex.EncodeToString(h.Sum(nil))
	return d, nil
}

func (c *Client) confirm(ctx context.Context, expected Device) error {
	current, err := c.Inspect(ctx)
	if err != nil {
		return err
	}
	if current.Unsupported != "" || current != expected {
		return errChanged
	}
	return nil
}

// owut 是按需运行的命令. 安装后复核可执行文件, 系统固件由另一次明确的请求下载.
func (c *Client) Setup(ctx context.Context, d Device) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if !d.NeedsSetup {
		return errChanged
	}
	if err := c.confirm(ctx, d); err != nil {
		return err
	}
	var err error
	switch {
	case c.executable(apk):
		err = c.run(exec.CommandContext(ctx, apk, "--update-cache", "add", "owut"))
	case c.executable(opkg):
		err = c.run(exec.CommandContext(ctx, opkg, "update"))
		if err == nil {
			err = c.run(exec.CommandContext(ctx, opkg, "install", "owut"))
		}
	default:
		return errSetup
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || !c.executable(owut) {
		return errSetup
	}
	return nil
}
