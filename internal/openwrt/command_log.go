package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"

	"capybara/internal/diagnostics"
)

// 只提取固定故障分类和退出码. 命令参数, 输入输出和原始错误都可能含有配置密钥.
func stepReason(ctx context.Context, err error) string {
	switch {
	case ctx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case ctx.Err() == context.Canceled || errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, ErrWiFiConflict), errors.Is(err, ErrWiFiSharedLAN),
		errors.Is(err, ErrDeviceBlockChanged), errors.Is(err, ErrDeviceBlockUnsupported),
		errors.Is(err, ErrHostnameChanged), errors.Is(err, ErrHostnamePending),
		errors.Is(err, ErrHostConflict), errors.Is(err, ErrHostsChanged), errors.Is(err, ErrHostsPending):
		return "conflict"
	case errors.Is(err, ErrHostnameUnconfirmed):
		return "hostname_unconfirmed"
	case errors.Is(err, ErrInvalidWiFi):
		return "invalid"
	case errors.Is(err, errResponse):
		return "response"
	case errors.Is(err, errUnavailable), errors.Is(err, os.ErrNotExist):
		return "unavailable"
	case errors.Is(err, ErrWiFiRollback):
		return "rollback"
	default:
		return "command"
	}
}

func logStep(ctx context.Context, action string, start time.Time, err error) {
	if err == nil {
		diagnostics.Info(ctx, action, "success", diagnostics.Elapsed(start))
		return
	}
	reason := stepReason(ctx, err)
	write := diagnostics.Error
	if reason == "conflict" || reason == "invalid" || reason == "canceled" {
		write = diagnostics.Warn
	}
	write(ctx, action, "failed", diagnostics.Elapsed(start), diagnostics.Reason(reason), diagnostics.ExitCode(err))
}

// UCI 查询也用于页面轮询. 仅在调试模式下记录单次命令的执行情况.
func (c *Client) runUCICommand(ctx context.Context, cmd *exec.Cmd) error {
	start := time.Now()
	err := c.run(cmd)
	if err != nil {
		diagnostics.Debug(ctx, "system.uci", "failed", diagnostics.Elapsed(start),
			diagnostics.Reason(stepReason(ctx, err)), diagnostics.ExitCode(err))
	} else {
		diagnostics.Debug(ctx, "system.uci", "success", diagnostics.Elapsed(start))
	}
	return err
}
