package openwrt

import (
	"context"
	"errors"
	"path/filepath"

	"capybara/internal/store"
)

var (
	ErrRebootPlanChanged = errors.New("openwrt: reboot plan changed")
	ErrCronConflict      = errors.New("openwrt: conflicting cron schedule")
	ErrCronMissing       = errors.New("openwrt: cron service unavailable")
	ErrCronStopped       = errors.New("openwrt: cron inactive or autostart disabled")
	ErrCronPending       = errors.New("openwrt: reboot guard migration pending")
	ErrCronRollback      = errors.New("openwrt: failed to restore cron schedule")
	cronWrites           = make(chan struct{}, 1)
)

type cronManager struct {
	client *Client
	path   string
}

func (c *Client) RebootPlan(ctx context.Context) (store.RebootPlan, error) {
	return (cronManager{c, RootCrontabPath}).read(ctx)
}

func (c *Client) SetRebootPlan(ctx context.Context, expected, next store.RebootPlan) error {
	return (cronManager{c, RootCrontabPath}).edit(ctx, expected, next)
}

func (c *Client) ReplaceImportRebootPlan(ctx context.Context, expected, next store.RebootPlan, rollback bool) error {
	opts := cronWriteOptions{importExpected: &expected, rollback: rollback}
	if err := (cronManager{c, RootCrontabPath}).savePlan(ctx, next, opts); err != nil {
		return err
	}
	// 临时文件已同步, 确认原子替换的目录项落盘后才能推进导入进度.
	return syncConfigDir(filepath.Dir(RootCrontabPath))
}

// MigrateRebootPlan 优先升级旧 cron 命令, 缺少受管段时使用待交接的 SQLite 计划.
func (c *Client) MigrateRebootPlan(ctx context.Context, p store.RebootPlan) error {
	return (cronManager{c, RootCrontabPath}).save(ctx, p, true)
}

// 改变系统时区后, 已运行的 crond 需要重新读取本地时间规则.
func (c *Client) ReloadCronTimezone(ctx context.Context) error {
	return (cronManager{c, c.timezoneCronPath}).reloadTimezone(ctx)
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
	return m.savePlan(ctx, p, cronWriteOptions{migrate: migrate})
}

func (m cronManager) edit(ctx context.Context, expected, next store.RebootPlan) error {
	if !expected.Valid() {
		return ErrCronConflict
	}
	return m.savePlan(ctx, next, cronWriteOptions{editExpected: &expected})
}

type cronWriteOptions struct {
	migrate        bool
	editExpected   *store.RebootPlan
	importExpected *store.RebootPlan
	rollback       bool
}

func (m cronManager) savePlan(ctx context.Context, p store.RebootPlan, opts cronWriteOptions) error {
	if !p.Valid() {
		return ErrCronConflict
	}
	unlock, err := lockCron(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	expected := opts.importExpected
	old, section, err := m.load()
	if err != nil {
		if expected != nil && errors.Is(err, ErrCronConflict) {
			// 受管段已被外部改写. 原子替换阶段发现的并发编辑则留待重新读取.
			return ErrImportConflict
		}
		return err
	}
	if expected != nil {
		if section.plan.Equal(p) {
			// 进程可能在原子替换任务表之后, 通知运行中的 cron 之前退出.
			if expected.Enabled || p.Enabled {
				state, err := m.state(ctx)
				if errors.Is(err, ErrCronMissing) {
					return nil
				}
				if err != nil || !state.running {
					return err
				}
				return m.start(ctx, "reload")
			}
			return nil
		}
		if !section.plan.Equal(*expected) {
			return ErrImportConflict
		}
	}
	// 在写锁内只比较受管计划. 已达到目标的重试保留原文件格式, 继续核对 cron 状态.
	original := opts.editExpected
	if original != nil && !section.plan.Equal(*original) && !section.plan.Equal(p) {
		return ErrRebootPlanChanged
	}
	err = m.writePlan(ctx, old, section, p, opts)
	if original != nil && errors.Is(err, ErrCronConflict) {
		// SSH 可能在读取和原子替换之间改写文件. 只把可解析的新计划识别为表单过期.
		if _, current, checkErr := m.load(); checkErr == nil && !current.plan.Equal(*original) {
			return ErrRebootPlanChanged
		}
	}
	return err
}

func (m cronManager) writePlan(ctx context.Context, old cronFile, section cronSection, p store.RebootPlan, opts cronWriteOptions) error {
	upgrading := opts.migrate && section.present()
	next := cronFile{exists: true}
	if opts.editExpected != nil && !section.legacy && section.plan.Equal(p) {
		next = old
	} else if upgrading {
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
	if p.Enabled && !opts.rollback {
		dependencies = rebootDependencies
	}
	state, err := m.state(ctx, dependencies...)
	if err != nil && (!errors.Is(err, ErrCronMissing) || p.Enabled && !opts.rollback) {
		return err
	}
	// 还原计划和升级已有命令时仅重载运行中的服务, 保留管理员设置的自启和停用状态.
	return m.commit(ctx, old, next, state, p.Enabled && !upgrading && !opts.rollback)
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
