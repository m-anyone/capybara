package openwrt

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var (
	ErrInvalidHostname = errors.New("openwrt: invalid hostname")
	hostnamePattern    = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
)

func ValidHostname(name string) bool {
	return hostnamePattern.MatchString(name)
}

// 按绝对路径加载使 libuci 只读取磁盘配置, 隔离其他会话暂存的变更.
// 只在主机名变化时提交 system, 由 libuci 原子替换配置文件.
const hostnameCode = `
let name = require("fs").stdin.read("all");
if (type(name) != "string" || !length(name)) exit(1);
let config = require("uci").cursor();
if (!config.load("/etc/config/system")) exit(1);
let section = config.get_first("system", "system");
if (!section) exit(1);
if (config.get("system", section, "hostname") !== name) {
    if (!config.set("system", section, "hostname", name)) exit(1);
    if (!config.commit("system")) exit(1);
}
`

func (c *Client) SetHostname(ctx context.Context, name string) error {
	return c.setHostname(ctx, name, "/proc/sys/kernel/hostname")
}

func (c *Client) setHostname(ctx context.Context, name, path string) error {
	if !ValidHostname(name) {
		return ErrInvalidHostname
	}
	unlock, err := lockSystem(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	// 和 OpenWrt 的 system 服务一样, 直接更新内核主机名, system.board 即时可见.
	previous, err := os.ReadFile(path)
	if err != nil {
		return errUnavailable
	}
	next := []byte(name + "\n")
	changed := !bytes.Equal(previous, next)
	if changed {
		if err := os.WriteFile(path, next, 0600); err != nil {
			return errUnavailable
		}
	}

	// 进入写入阶段后使用独立的超时, 让提交或回滚可以在浏览器断开后完成.
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(commit, "/usr/bin/ucode", "-e", hostnameCode)
	cmd.Stdin = strings.NewReader(name)
	if err := c.runUCICommand(commit, cmd); err != nil {
		if changed && os.WriteFile(path, previous, 0600) != nil {
			return errors.New("openwrt: hostname rollback failed")
		}
		return errUnavailable
	}
	return nil
}
