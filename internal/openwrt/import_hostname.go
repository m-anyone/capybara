package openwrt

import (
	"context"
	"errors"
)

var ErrImportConflict = errors.New("openwrt: system configuration changed during import")

func (c *Client) ReplaceImportHostname(ctx context.Context, expected, next HostnameState, rollback bool) error {
	if err := c.replaceImportHostname(ctx, expected, next, rollback); err != nil {
		return err
	}
	return syncUCIConfig("/etc/config", "system")
}

func (c *Client) replaceImportHostname(ctx context.Context, expected, next HostnameState, rollback bool) error {
	original, imported := expected, next
	if rollback {
		original, imported = next, expected
	}
	if !original.Valid() || !ValidHostname(imported.Hostname) || imported.Configured != imported.Hostname {
		return ErrInvalidHostname
	}
	unlock, err := lockSystem(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	// 回滚时即使存在暂存, 也可以确认两处原值仍然完好. 真正写入时脚本会检查暂存.
	current, err := c.readHostname(ctx, false)
	if err != nil || current == next {
		return err
	}
	// 断电时 UCI 和内核可能只完成了其中一步. 恢复旧 UCI 后重启也会让内核重新载入配置.
	if current.Configured != expected.Configured && current.Configured != next.Configured {
		return ErrImportConflict
	}
	rebooted := rollback && current.Configured == next.Configured && current.Hostname == next.ConfiguredName()
	if current.Hostname != expected.Hostname && current.Hostname != next.Hostname && !rebooted {
		return ErrImportConflict
	}

	// 始终先提交 UCI, 再更新内核. 每次写入都核对两处原值, 命令超时后以回读结果为准.
	saved := HostnameState{Hostname: current.Hostname, Configured: next.Configured}
	for _, step := range [...]HostnameState{saved, next} {
		if current == step {
			continue
		}
		got, err := c.changeHostname(ctx, current, step)
		if errors.Is(err, ErrHostnameChanged) {
			return ErrImportConflict
		}
		if err != nil || got == next {
			return err
		}
		if got == current {
			return errUnavailable
		}
		if got != step {
			return ErrImportConflict
		}
		current = got
	}
	return nil
}
