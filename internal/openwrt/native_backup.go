package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const MaxNativeBackupBytes = 16 << 20

type FirmwareIdentity struct {
	Board   string `json:"board"`
	Model   string `json:"model"`
	Target  string `json:"target"`
	Version string `json:"version"`
}

// 二进制归档只通过管道传送. 写入时检查大小, 保证超限时整份备份失败.
type nativeArchive struct {
	data     []byte
	overflow bool
}

func (b *nativeArchive) Write(p []byte) (int, error) {
	if b.overflow || len(p) > MaxNativeBackupBytes-len(b.data) {
		b.overflow = true
		return 0, errResponse
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

func (c *Client) BackupOpenWrt(ctx context.Context) ([]byte, error) {
	var archive nativeArchive
	if err := c.nativeCommand(ctx, nil, &archive, "/sbin/sysupgrade", "-b", "-"); err != nil {
		return nil, err
	}
	if archive.overflow || len(archive.data) == 0 {
		return nil, errResponse
	}
	return archive.data, nil
}

// RestoreOpenWrt 接收调用方已按目标机文件清单重新验证和打包的归档.
func (c *Client) RestoreOpenWrt(ctx context.Context, archive []byte) error {
	if len(archive) == 0 || len(archive) > MaxNativeBackupBytes {
		return errResponse
	}
	return c.nativeCommand(ctx, bytes.NewReader(archive), nil, "/sbin/sysupgrade", "-r", "-")
}

func (c *Client) BackupFiles(ctx context.Context) ([]string, error) {
	var out statusBuffer
	if err := c.nativeCommand(ctx, nil, &out, "/sbin/sysupgrade", "-l"); err != nil {
		return nil, err
	}
	var files []string
	for line := range strings.Lines(string(out)) {
		name := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if name == "" {
			continue
		}
		// 按完整行保留文件名内的空格, 同时要求路径是规范的绝对路径.
		if !path.IsAbs(name) || path.Clean(name) != name || name == "/" || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, errResponse
		}
		files = append(files, name)
	}
	if len(files) == 0 {
		return nil, errResponse
	}
	return files, nil
}

func (c *Client) FirmwareIdentity(ctx context.Context) (FirmwareIdentity, error) {
	var out statusBuffer
	if err := c.nativeCommand(ctx, nil, &out, "/bin/ubus", "call", "system", "board"); err != nil {
		return FirmwareIdentity{}, err
	}
	var board struct {
		Name    string `json:"board_name"`
		Model   string `json:"model"`
		Release struct {
			Target  string `json:"target"`
			Version string `json:"version"`
		} `json:"release"`
	}
	if !utf8.Valid(out) || json.Unmarshal(out, &board) != nil {
		return FirmwareIdentity{}, errResponse
	}
	info := FirmwareIdentity{Board: board.Name, Model: board.Model, Target: board.Release.Target, Version: board.Release.Version}
	for _, field := range []string{info.Board, info.Model, info.Target, info.Version} {
		if strings.TrimSpace(field) == "" || strings.IndexFunc(field, unicode.IsControl) >= 0 {
			return FirmwareIdentity{}, errResponse
		}
	}
	return info, nil
}

// 仅调用固定命令和参数, 屏蔽可能包含路径、凭据的标准错误及执行错误.
func (c *Client) nativeCommand(ctx context.Context, in io.Reader, out io.Writer, program string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stdin, cmd.Stdout = in, out
	cmd.WaitDelay = time.Second
	err := c.run(cmd)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errResponse) {
		return errResponse
	}
	if err != nil {
		return errUnavailable
	}
	return nil
}
