package openwrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"capybara/internal/atomicfile"
	"capybara/internal/diagnostics"
)

// /var/run 记录同一次开机内的 UCI 提交和重载. 路由器重启后 dnsmasq 直接读取正式配置.
func (c *Client) beginDeviceName(change deviceNameChange) error {
	raw, err := json.Marshal(change)
	if err != nil {
		return err
	}
	err = installManagedFile(c.deviceNamePath, string(raw))
	if errors.Is(err, errManagedSync) || errors.Is(err, os.ErrExist) {
		return ErrDeviceHostnameRecovery
	}
	return err
}

func readDeviceNameChange(path string) (*deviceNameChange, error) {
	var change deviceNameChange
	_, err := readManagedFile(path, recoverPrivateRecord, 4096, func(raw []byte) bool {
		if json.Unmarshal(raw, &change) != nil || change.MAC == "" || DeviceMAC(change.MAC) != change.MAC ||
			!change.Before.valid() || !ValidDeviceHostname(change.After.Hostname) ||
			change.Before == change.After || change.Before.withName(change.After.Hostname) != change.After {
			return false
		}
		want, err := json.Marshal(change)
		return err == nil && bytes.Equal(raw, want)
	})
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case errors.Is(err, os.ErrInvalid), errors.Is(err, os.ErrPermission):
		return nil, ErrDeviceHostnameBlocked
	case err != nil:
		return nil, ErrDeviceHostnameRecovery
	}
	return &change, nil
}

// 已核对的记录先改名. 清理中断时只补做删除, 避免再次重载服务.
func (c *Client) finishDeviceName(change deviceNameChange) error {
	current, err := readDeviceNameChange(c.deviceNamePath)
	if err != nil {
		return err
	}
	if current == nil || *current != change {
		return ErrDeviceHostnameBlocked
	}
	done := c.deviceNamePath + ".done"
	if atomicfile.RenameNew(c.deviceNamePath, done) != nil || os.Remove(done) != nil {
		return ErrDeviceHostnameRecovery
	}
	return nil
}

func (c *Client) RecoverDeviceHostname(ctx context.Context) error {
	unlock, err := lockDeviceHostname(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return c.resumeDeviceName(ctx)
}

// 重试只让 dnsmasq 接续加载已提交的配置. 保存和回滚都可能在提交前后中断.
func (c *Client) resumeDeviceName(ctx context.Context) error {
	done := c.deviceNamePath + ".done"
	if old, err := readDeviceNameChange(done); err != nil {
		return err
	} else if old != nil && os.Remove(done) != nil {
		return ErrDeviceHostnameRecovery
	}
	change, err := readDeviceNameChange(c.deviceNamePath)
	if err != nil || change == nil {
		return err
	}
	current, err := c.readDeviceName(ctx, change.MAC)
	if err == nil && (current == change.Before || current == change.After) {
		if !c.dnsmasqRunning(ctx) {
			return ErrDeviceHostnameRecovery
		}
		current, err = c.reloadDeviceName(ctx, change.MAC, current)
	}
	switch {
	case errors.Is(err, ErrHostsPending):
		return ErrDeviceHostnameBlocked
	case errors.Is(err, ErrDeviceHostnameUnsupported), errors.Is(err, ErrHostnameChanged),
		err == nil && current != change.Before && current != change.After:
		// 管理员已经接管该租约, 保留其配置并结束本次操作.
		diagnostics.Warn(ctx, "devices.hostname_recovery", "skipped", diagnostics.Reason("conflict"))
	case err != nil:
		return ErrDeviceHostnameRecovery
	default:
		diagnostics.Info(ctx, "devices.hostname_recovery", "recovered")
	}
	return c.finishDeviceName(*change)
}
