package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"capybara/internal/store"
)

var errRollback = errors.New("configuration rollback failed")

// 编号对应恢复记录的位序, 与已有数据库中的记录保持一致.
const (
	importHostsStep = iota
	importHostnameStep
	importTimezoneStep
	importPlanStep
	importStepCount
)

type importStep struct {
	action  string
	changed bool
	replace func(context.Context) error
}

// 步骤编号随恢复记录落盘. 恢复时交换快照, 复用同一组带条件的写入操作.
func (a *api) importSteps(from, to importSystem, rollback bool) [importStepCount]importStep {
	previous, next := from.hostnameState(), to.hostnameState()
	return [importStepCount]importStep{
		importHostsStep: {"system.rollback_hosts", !slices.Equal(from.Hosts, to.Hosts), func(ctx context.Context) error {
			return a.router.ReplaceImportHosts(ctx, from.Hosts, to.Hosts)
		}},
		importHostnameStep: {"system.rollback_hostname", previous != next, func(ctx context.Context) error {
			return a.router.ReplaceImportHostname(ctx, previous, next, rollback)
		}},
		importTimezoneStep: {"system.rollback_timezone", from.Timezone != to.Timezone, func(ctx context.Context) error {
			err := a.router.ReplaceImportTimezone(ctx, from.Timezone, to.Timezone, rollback)
			return a.timezoneResult(ctx, err)
		}},
		importPlanStep: {"system.rollback_plan", !from.RebootPlan.Equal(to.RebootPlan), func(ctx context.Context) error {
			return a.router.ReplaceImportRebootPlan(ctx, from.RebootPlan, to.RebootPlan, rollback)
		}},
	}
}

func (a *api) restoreConfig(ctx context.Context, current configSnapshot, next backupConfig, w http.ResponseWriter, port int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pending := a.pendingPlan.Load() != nil
	if pending {
		// 旧版待迁移计划是期望值. 断电恢复需要保存系统真正执行的计划.
		plan, _, err := a.systemRebootPlan(ctx)
		if err != nil {
			return err
		}
		current.App.RebootPlan = plan
	}
	if next.App.Port == 0 {
		next.App.Port = current.App.Port
	}
	var app *store.Config
	if pending || current.App.Port != next.App.Port || current.App.MaxSessions != next.App.MaxSessions ||
		current.App.SessionTTLSeconds != next.App.SessionTTLSeconds || !slices.Equal(current.App.DeviceNotes, next.App.DeviceNotes) {
		app = &next.App
	}
	from, to := current.system(), next.system()
	steps := a.importSteps(from, to, false)
	if app == nil && !slices.ContainsFunc(steps[:], func(s importStep) bool { return s.changed }) {
		return nil
	}

	// 端口切换也会写管理防火墙. 在第一次系统写入前确认两份快照均可恢复且已落盘.
	before, err := from.snapshot()
	if err != nil {
		return err
	}
	target, err := to.snapshot()
	if err != nil {
		return err
	}
	if err := a.db.BeginConfigImport(ctx, before, target); err != nil {
		return err
	}
	err = a.applyPort(ctx, w, port, func(ctx context.Context) error {
		write, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		var pendingSteps int
		for i, step := range steps {
			if !step.changed {
				continue
			}
			// 写入意图先于 UCI 或 cron 提交, 覆盖系统已修改但函数尚未返回的中断.
			pendingSteps |= 1 << i
			if err := a.db.SetConfigImportPending(write, pendingSteps); err != nil {
				return err
			}
			if err := step.replace(write); err != nil {
				return err
			}
		}
		// SQLite 事务同时提交应用设置和清除记录, 两者共享同一个完成标志.
		if err := a.db.FinishConfigImport(write, app); err != nil {
			return err
		}
		a.pendingPlan.Store(nil)
		return nil
	})
	if err != nil && a.recoverConfigImport(context.WithoutCancel(ctx)) != nil {
		return errRollback
	}
	return err
}
