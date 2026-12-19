package openwrt

import (
	"context"
	"errors"
	"os"
	"strings"
)

var ErrImportConflict = errors.New("openwrt: system configuration changed during import")

// 只对已提交的 system 做条件更新. 除了比较快照, 还要在提交前检查其它会话的暂存.
const importHostnameCode = `
let uci = require("uci");
let config = uci.cursor();
if (!config.load("/etc/config/system")) exit(1);
let section = config.get_first("system", "system");
if (!section) exit(1);
let names = json(require("fs").stdin.read("all"));
let current = config.get("system", section, "hostname");
if (current !== names[1]) {
    if (current !== names[0]) { print("false"); exit(0); }
    if (length(uci.cursor().changes("system"))) exit(1);
    if (!config.set("system", section, "hostname", names[1]) || !config.commit("system")) exit(1);
    let check = uci.cursor();
    if (!check.load("/etc/config/system")) exit(1);
    let saved = check.get_first("system", "system");
    if (!saved || check.get("system", saved, "hostname") !== names[1]) exit(1);
}
print("true");
`

func (c *Client) ReplaceImportHostname(ctx context.Context, expected, next string) error {
	if err := c.replaceImportHostname(ctx, expected, next, "/proc/sys/kernel/hostname"); err != nil {
		return err
	}
	return syncUCIConfig("/etc/config", "system")
}

func (c *Client) replaceImportHostname(ctx context.Context, expected, next, path string) error {
	if !ValidHostname(expected) || !ValidHostname(next) {
		return ErrInvalidHostname
	}
	unlock, err := lockSystem(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	// 进程可能在提交 UCI 和更新内核之间中断. 两份值都允许处在本次导入的任一端.
	read := func() (string, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", errUnavailable
		}
		live := strings.TrimSuffix(string(data), "\n")
		if live != expected && live != next {
			return "", ErrImportConflict
		}
		return live, nil
	}
	if _, err := read(); err != nil {
		return err
	}
	var applied bool
	if err := c.runUCIScript(ctx, importHostnameCode, [2]string{expected, next}, &applied); err != nil {
		return err
	}
	if !applied {
		return ErrImportConflict
	}
	// 写入内核前再核对一次, 保护 SSH 在提交期间设置的设备名.
	live, err := read()
	if err != nil || live == next {
		return err
	}
	if err := os.WriteFile(path, []byte(next+"\n"), 0600); err != nil {
		return errUnavailable
	}
	live, err = read()
	if err != nil {
		return err
	}
	if live != next {
		return errUnavailable
	}
	return nil
}
