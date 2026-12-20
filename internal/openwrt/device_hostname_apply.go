package openwrt

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

type deviceNameChange struct {
	MAC    string           `json:"mac"`
	Before deviceNameRecord `json:"expected"`
	After  deviceNameRecord `json:"next"`
}

func (c *Client) deviceNameUCI(ctx context.Context, input any) (deviceNameRecord, error) {
	var result struct {
		State  string           `json:"state"`
		Record deviceNameRecord `json:"record"`
	}
	if err := c.runUCIScript(ctx, deviceHostnameCode, input, &result); err != nil {
		return deviceNameRecord{}, err
	}
	switch result.State {
	case "pending":
		return deviceNameRecord{}, ErrHostsPending
	case "conflict":
		return deviceNameRecord{}, ErrHostConflict
	case "unsupported":
		return deviceNameRecord{}, ErrDeviceHostnameUnsupported
	case "ok", "changed":
		if result.Record.valid() {
			if result.State == "changed" {
				return result.Record, ErrHostnameChanged
			}
			return result.Record, nil
		}
	}
	return deviceNameRecord{}, errResponse
}

func (c *Client) readDeviceName(ctx context.Context, mac string) (deviceNameRecord, error) {
	return c.deviceNameUCI(ctx, map[string]string{"mac": mac})
}

// 进程超时可能发生在 commit 之后. 正向提交和回滚都只尝试一次, 用正式配置判定结果.
func (c *Client) commitDeviceName(ctx context.Context, change deviceNameChange) (deviceNameRecord, error) {
	current, err := c.deviceNameUCI(ctx, change)
	if err == nil && current != change.After {
		err = errResponse
	}
	if !errors.Is(err, errUnavailable) && !errors.Is(err, errResponse) {
		return current, err
	}
	current, readErr := c.readDeviceName(ctx, change.MAC)
	switch {
	case readErr != nil:
		return current, ErrDeviceHostnameRecovery
	case current == change.Before:
		return current, err
	case current == change.After:
		return current, nil
	default:
		return current, ErrHostnameChanged
	}
}

func (c *Client) reloadDeviceName(ctx context.Context, mac string, want deviceNameRecord) (deviceNameRecord, error) {
	reload, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := c.reloadDNSMasq(reload); err != nil {
		return deviceNameRecord{}, errUnavailable
	}
	current, err := c.readDeviceName(ctx, mac)
	if err == nil && current != want {
		err = ErrHostnameChanged
	}
	if err != nil && !errors.Is(err, ErrHostnameChanged) && !errors.Is(err, ErrDeviceHostnameUnsupported) {
		err = ErrDeviceHostnameRecovery
	}
	return current, err
}

// 保存和后台恢复前确认 dnsmasq 已在运行, 避免重载时启动管理员停用的服务.
func (c *Client) dnsmasqRunning(ctx context.Context) bool {
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return c.run(exec.CommandContext(check, dnsmasqService, "running")) == nil
}

func (c *Client) applyDeviceName(ctx context.Context, change deviceNameChange) (deviceNameRecord, error) {
	if !c.dnsmasqRunning(ctx) {
		return deviceNameRecord{}, errUnavailable
	}
	if err := ctx.Err(); err != nil {
		return deviceNameRecord{}, err
	}
	if err := c.beginDeviceName(change); err != nil {
		return deviceNameRecord{}, err
	}
	// 浏览器断开后仍然完成应用或回滚, 每个外部命令有独立时限.
	ctx = context.WithoutCancel(ctx)
	current, err := c.commitDeviceName(ctx, change)
	if err == nil {
		current, err = c.reloadDeviceName(ctx, change.MAC, change.After)
		if errors.Is(err, errUnavailable) {
			// DNS 服务应用失败时只撤销仍匹配目标值的名称, 保护同时发生的外部编辑.
			current, err = c.rollbackDeviceName(ctx, change)
		}
	}
	if !errors.Is(err, ErrDeviceHostnameRecovery) {
		if finishErr := c.finishDeviceName(change); finishErr != nil {
			return current, finishErr
		}
	}
	return current, err
}

func (c *Client) rollbackDeviceName(ctx context.Context, change deviceNameChange) (deviceNameRecord, error) {
	current, err := c.commitDeviceName(ctx, deviceNameChange{change.MAC, change.After, change.Before})
	if err == nil {
		current, err = c.reloadDeviceName(ctx, change.MAC, change.Before)
	}
	switch {
	case err == nil:
		return current, errUnavailable
	case errors.Is(err, ErrHostnameChanged), errors.Is(err, ErrDeviceHostnameUnsupported):
		return current, err
	default:
		return current, ErrDeviceHostnameRecovery
	}
}
