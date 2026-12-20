package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"time"
)

const statusCode = `
let bus = require("ubus").connect(null, 1);
if (!bus) exit(1);
let board = bus.call("system", "board", {});
if (bus.error()) exit(1);
let info = bus.call("system", "info", {});
if (bus.error()) exit(1);
// 设备可能只配置一个接口, 缺失的接口由 ubus 返回 null.
let lan = bus.call("network.interface.lan", "status", {});
let wan = bus.call("network.interface.wan", "status", {});
printf("%J", { board: board, info: info, lan: lan, wan: wan });
`

type statusBuffer []byte

func (b *statusBuffer) Write(p []byte) (int, error) {
	if len(*b)+len(p) > maxResponse {
		return 0, errResponse
	}
	*b = append(*b, p...)
	return len(p), nil
}

// 使用固定的本机脚本, 只读取设备信息与运行状态.
func (c *Client) readStatus(ctx context.Context, output *statusBuffer) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", statusCode)
	cmd.Stdout = output
	if err := c.run(cmd); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errResponse) {
			return errResponse
		}
		return errUnavailable
	}
	return nil
}

// 主机名和时区共用 system 配置文件. 从读取旧值到提交或回滚始终串行执行.
var systemWrites = make(chan struct{}, 1)

func lockSystem(ctx context.Context) (func(), error) {
	select {
	case systemWrites <- struct{}{}:
		unlock := func() { <-systemWrites }
		if err := ctx.Err(); err != nil {
			unlock()
			return nil, err
		}
		return unlock, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// UCI 操作共用固定脚本, 通过标准输入传递用户数据, 限制执行时间和响应大小.
func (c *Client) runUCIScript(ctx context.Context, script string, input any, out any) error {
	return c.runUCIWithFiles(ctx, script, input, out)
}

func (c *Client) runUCIWithFiles(ctx context.Context, script string, input any, out any, files ...*os.File) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ucode", "-e", script)
	cmd.ExtraFiles = files
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return errResponse
		}
		cmd.Stdin = bytes.NewReader(data)
	}
	var raw statusBuffer
	cmd.Stdout = &raw
	if c.runUCICommand(ctx, cmd) != nil {
		return errUnavailable
	}
	if out != nil && json.Unmarshal(raw, out) != nil {
		return errResponse
	}
	return nil
}
