package openwrt

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

const cronService = "/etc/init.d/cron"

var rebootDependencies = []string{"/sbin/reboot", "/usr/bin/ucode", "/usr/bin/logger", "/bin/date"}

type cronState struct {
	running bool
	enabled bool
}

func (m cronManager) command(ctx context.Context, action string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return m.client.run(exec.CommandContext(ctx, cronService, action))
}

func (m cronManager) check(ctx context.Context, action string) (bool, error) {
	ok, err := serviceStatus(m.command(ctx, action))
	if err != nil {
		return false, errUnavailable
	}
	return ok, nil
}

// rc.common 的 running 和 enabled 返回 1 表示关闭. 执行异常时保持原配置.
func serviceStatus(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	var status interface{ ExitCode() int }
	if errors.As(err, &status) && status.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func (m cronManager) state(ctx context.Context, dependencies ...string) (cronState, error) {
	// 停用和回滚只依赖 cron 本身, 让缺少命令依赖的设备也能撤销运行中的任务.
	paths := append([]string{cronService, "/usr/sbin/crond"}, dependencies...)
	for _, path := range paths {
		f, err := m.client.stat(path)
		if err != nil || !f.Mode().IsRegular() || f.Mode().Perm()&0111 == 0 {
			return cronState{}, ErrCronMissing
		}
	}
	running, err := m.check(ctx, "running")
	if err != nil {
		return cronState{}, err
	}
	enabled, err := m.check(ctx, "enabled")
	return cronState{running, enabled}, err
}

// procd 的服务注册和实际启动异步完成. 在有限时间内核对进程状态.
func (m cronManager) start(ctx context.Context, action string) error {
	if err := m.command(ctx, action); err != nil {
		return ErrCronStopped
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		running, err := m.check(ctx, "running")
		if err != nil {
			return err
		}
		if running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ErrCronStopped
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (m cronManager) apply(ctx context.Context, state cronState, enabled, changed bool) error {
	if enabled && !state.enabled {
		if err := m.command(ctx, "enable"); err != nil {
			return ErrCronStopped
		}
		if ok, err := m.check(ctx, "enabled"); err != nil || !ok {
			return ErrCronStopped
		}
	}
	if enabled && !state.running {
		return m.start(ctx, "start")
	}
	// 只让 procd 重载发生变化的任务表. 暂停计划时保留其它 cron 任务和自启状态.
	if state.running && changed {
		return m.start(ctx, "reload")
	}
	return nil
}

func (m cronManager) restore(ctx context.Context, old cronState, changed bool) bool {
	state, err := m.state(ctx)
	if err != nil {
		return false
	}
	ok := true
	if old.running && (changed || !state.running) {
		ok = m.start(ctx, "reload") == nil
	} else if !old.running && state.running {
		ok = m.command(ctx, "stop") == nil
	}
	if !old.enabled && state.enabled {
		ok = m.command(ctx, "disable") == nil && ok
	}
	return ok
}
