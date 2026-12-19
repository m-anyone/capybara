package server

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	"capybara/internal/diagnostics"
)

var errRollback = errors.New("configuration rollback failed")

// 按顺序应用差异, 先处理可能与目标机现有 DNS 冲突的记录. 最后用单个 SQLite 事务提交应用设置.
func (a *api) restoreConfig(ctx context.Context, current, next backupConfig) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	var undo []func(context.Context) error
	defer func() {
		if err == nil {
			return
		}
		// 逆序还原已成功的步骤. 某一步失败时继续尝试其余恢复操作.
		rollback, stop := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		defer stop()
		if len(undo) == 0 {
			return
		}
		start := time.Now()
		for _, restore := range slices.Backward(undo) {
			if restore(rollback) != nil {
				err = errRollback
			}
		}
		if errors.Is(err, errRollback) {
			diagnostics.Error(rollback, "system.rollback", "failed", diagnostics.Elapsed(start))
		} else {
			diagnostics.Info(rollback, "system.rollback", "success", diagnostics.Elapsed(start))
		}
	}()
	if !slices.Equal(current.Hosts, next.Hosts) {
		if err = a.router.SetHosts(ctx, next.Hosts); err != nil {
			return err
		}
		undo = append(undo, func(c context.Context) error { return a.router.SetHosts(c, current.Hosts) })
	}
	if current.Hostname != next.Hostname {
		if err = a.router.SetHostname(ctx, next.Hostname); err != nil {
			return err
		}
		undo = append(undo, func(c context.Context) error { return a.router.SetHostname(c, current.Hostname) })
	}
	if current.Timezone != next.Timezone {
		if err = a.router.SetTimezone(ctx, next.Timezone); err != nil {
			return err
		}
		undo = append(undo, func(c context.Context) error { return a.router.SetTimezone(c, current.Timezone) })
	}
	pending := a.pendingPlan.Load() != nil
	if pending || !reflect.DeepEqual(current.App.RebootPlan, next.App.RebootPlan) {
		// 待迁移计划只是旧版期望值, 回滚需要以当前系统实际状态为准.
		previous := current.App.RebootPlan
		if pending {
			previous, err = a.router.RebootPlan(ctx)
			if err != nil {
				return err
			}
		}
		if err = a.router.SetRebootPlan(ctx, next.App.RebootPlan); err != nil {
			return err
		}
		undo = append(undo, func(c context.Context) error { return a.router.SetRebootPlan(c, previous) })
	}
	// 只更改计划时跳过 SQLite, 避免重写所有设备备注.
	current.App.RebootPlan = next.App.RebootPlan
	if next.App.Port == 0 {
		next.App.Port = current.App.Port
	}
	if pending || !reflect.DeepEqual(current.App, next.App) {
		if err = a.db.ImportConfig(ctx, next.App); err != nil {
			return err
		}
		a.pendingPlan.Store(nil)
	}
	return nil
}
