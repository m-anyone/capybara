package server

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"time"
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
		for _, restore := range slices.Backward(undo) {
			if restore(rollback) != nil {
				err = errRollback
			}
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
	if !reflect.DeepEqual(current.App, next.App) {
		return a.db.ImportConfig(ctx, next.App)
	}
	return nil
}
