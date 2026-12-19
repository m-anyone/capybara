package openwrt

import (
	"context"
	"errors"

	"capybara/internal/store"
)

var (
	ErrCronConflict = errors.New("openwrt: conflicting cron schedule")
	ErrCronMissing  = errors.New("openwrt: cron service unavailable")
	ErrCronStopped  = errors.New("openwrt: cron inactive or autostart disabled")
	ErrCronPending  = errors.New("openwrt: reboot guard migration pending")
	ErrCronRollback = errors.New("openwrt: failed to restore cron schedule")
	cronWrites      = make(chan struct{}, 1)
)

type cronManager struct {
	client *Client
	path   string
}

func (c *Client) RebootPlan(ctx context.Context) (store.RebootPlan, error) {
	return (cronManager{c, RootCrontabPath}).read(ctx)
}

func (c *Client) SetRebootPlan(ctx context.Context, p store.RebootPlan) error {
	return (cronManager{c, RootCrontabPath}).save(ctx, p, false)
}

// MigrateRebootPlan 优先升级旧 cron 命令, 缺少受管段时使用待交接的 SQLite 计划.
func (c *Client) MigrateRebootPlan(ctx context.Context, p store.RebootPlan) error {
	return (cronManager{c, RootCrontabPath}).save(ctx, p, true)
}

// 改变系统时区后, 已运行的 crond 需要重新读取本地时间规则.
func (c *Client) ReloadCronTimezone(ctx context.Context) error {
	return (cronManager{c, RootCrontabPath}).reloadTimezone(ctx)
}

func lockCron(ctx context.Context) (func(), error) {
	select {
	case cronWrites <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-cronWrites
			return nil, err
		}
		return func() { <-cronWrites }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m cronManager) load() (cronFile, cronSection, error) {
	file, err := readCronFile(m.path)
	if err != nil {
		return cronFile{}, cronSection{}, err
	}
	section, err := parseCron(file.body)
	return file, section, err
}

func (m cronManager) read(ctx context.Context) (store.RebootPlan, error) {
	unlock, err := lockCron(ctx)
	if err != nil {
		return store.RebootPlan{}, err
	}
	defer unlock()
	_, section, err := m.load()
	if err != nil || !section.plan.Enabled {
		return section.plan, err
	}
	// 故障时仍返回已保存计划, 供界面显示和重新启用.
	state, err := m.state(ctx, rebootDependencies...)
	if err == nil && (!state.enabled || !state.running) {
		err = ErrCronStopped
	}
	if err == nil && section.legacy {
		err = ErrCronPending
	}
	return section.plan, err
}

func (m cronManager) save(ctx context.Context, p store.RebootPlan, migrate bool) error {
	if !p.Valid() {
		return ErrCronConflict
	}
	unlock, err := lockCron(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	old, section, err := m.load()
	if err != nil {
		return err
	}
	upgrading := migrate && section.present()
	next := cronFile{exists: true}
	if upgrading {
		if !section.legacy {
			return nil
		}
		p = section.plan
		next.body = section.upgrade(old.body)
	} else {
		if !section.present() && !p.Enabled && p.Time == store.DefaultRebootPlan().Time && len(p.Days) == 7 {
			return nil
		}
		next.body = section.replace(old.body, p)
	}
	if !section.plan.Enabled && !p.Enabled {
		// 注释中的计划仅涉及文件, 让管理员决定其它 cron 任务的运行状态.
		if old == next {
			return nil
		}
		return replaceCronFile(m.path, old, next)
	}
	var dependencies []string
	if p.Enabled {
		dependencies = rebootDependencies
	}
	state, err := m.state(ctx, dependencies...)
	if err != nil && (p.Enabled || !errors.Is(err, ErrCronMissing)) {
		return err
	}
	// 升级已有命令时仅重载运行中的服务, 保留管理员设置的开机启动和停用状态.
	return m.commit(ctx, old, next, state, p.Enabled && !upgrading)
}

// 受管任务共用同一把写锁. 从替换任务表到服务核验和回滚全程持锁.
func (m cronManager) commit(ctx context.Context, old, next cronFile, state cronState, enable bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 文件替换后, 即使客户端断线也要完成服务核验或回滚.
	ctx = context.WithoutCancel(ctx)
	if old != next {
		if err := replaceCronFile(m.path, old, next); err != nil {
			return err
		}
	}
	if err := m.apply(ctx, state, enable, old != next); err != nil {
		if old != next && replaceCronFile(m.path, next, old) != nil {
			return ErrCronRollback
		}
		if !m.restore(ctx, state, old != next) {
			return ErrCronRollback
		}
		return err
	}
	return nil
}

func (m cronManager) reloadTimezone(ctx context.Context) error {
	unlock, err := lockCron(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	file, section, err := m.load()
	// 重启计划和流量归档均按路由器本地时间执行.
	if err != nil || !section.plan.Enabled {
		if entry, err := trafficCronEntry(file.body); err != nil || entry == "" {
			return nil
		}
	}
	state, err := m.state(ctx)
	if errors.Is(err, ErrCronMissing) || (err == nil && !state.running) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.start(context.WithoutCancel(ctx), "restart")
}
