package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// UpgradeRebootGuard 在启动恢复配置前升级受管的重启命令. 路由器开机时 cron 会读取最新任务表.
func (c *Client) UpgradeRebootGuard(ctx context.Context) error {
	return (cronManager{c, RootCrontabPath}).upgradeRebootGuard(ctx, "/var/run/capybara-reboot-cron.pending")
}

func (m cronManager) upgradeRebootGuard(ctx context.Context, marker string) error {
	unlock, err := lockCron(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	old, section, err := m.load()
	next := old
	if errors.Is(err, ErrCronConflict) && old.exists {
		for _, previous := range []string{previousTimedCommand, previousScheduledCommand} {
			section, err = parseCronCommand(old.body, previous)
			if err != nil {
				continue
			}
			// 仅替换已核实的受管段内的命令, 保留原来的星期顺序, 空白和停用注释.
			block := old.body[section.start:section.end]
			next.body = old.body[:section.start] + strings.Replace(block, previous, scheduledCommand, 1) + old.body[section.end:]
			break
		}
	}
	if err != nil {
		return err
	}

	// 任务表原子替换和 cron 重载之间服务可能退出. /var/run 的标记只需跨同一次开机保留.
	pending, err := cronReloadPending(marker)
	if err != nil || old == next && !pending {
		return err
	}
	var state cronState
	if section.plan.Enabled || pending {
		state, err = m.state(ctx)
		if err != nil && !errors.Is(err, ErrCronMissing) {
			return err
		}
	}
	if old != next {
		if state.running && !pending {
			f, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			pending = true
		}
		if err := m.commit(ctx, old, next, state, false); err != nil {
			return err
		}
		if err := syncConfigDir(filepath.Dir(m.path)); err != nil {
			return err
		}
	} else if state.running {
		if err := m.start(ctx, "reload"); err != nil {
			return err
		}
	}
	if pending {
		return os.Remove(marker)
	}
	return nil
}

func cronReloadPending(path string) (bool, error) {
	f, err := openConfigFile(path, true)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, f.Close()
}
