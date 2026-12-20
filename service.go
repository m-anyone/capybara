package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/rebootlock"
	"capybara/internal/server"
	"capybara/internal/store"
	"capybara/internal/update"
)

type startup struct {
	addr, path string
	trial      *update.Trial
	recovery   *update.Recovery
	guard      *rebootlock.Transition
}

func serve(ctx context.Context, addr, path string, trial *update.Trial, guard *rebootlock.Transition) error {
	web, err := fs.Sub(assets, "web/dist")
	if err != nil {
		return err
	}
	s := startup{addr: addr, path: path, trial: trial, guard: guard}
	var failure string
	if trial == nil {
		s.recovery, err = update.Recover(path)
		if err != nil {
			diagnostics.Error(ctx, "service.recovery", "failed", diagnostics.Reason("storage"))
			return update.ErrStorage
		}
		if update.WasRolledBack() {
			failure = "rollback"
			diagnostics.Error(ctx, "service.restart", "failed", diagnostics.Reason("restart"))
		} else if s.recovery != nil && s.recovery.Reverted {
			failure = "rollback"
		}
	}
	for {
		program := update.NewProgram(s.path)
		restart, err := s.run(ctx, web, program, failure)
		if program.Discard() != nil {
			diagnostics.Warn(ctx, "service.cleanup", "failed", diagnostics.Reason("storage"))
		}
		if !restart || ctx.Err() != nil {
			return err
		}
		// exec 成功后内核直接接管. 快照写入或进程切换失败时重新打开当前版本.
		s.trial, s.recovery = nil, nil
		failure = "restart"
		if errors.Is(err, update.ErrStorage) {
			failure = "storage"
		}
		diagnostics.Error(ctx, "service.restart", "failed", diagnostics.Reason(failure))
	}
}

func (s startup) run(ctx context.Context, web fs.FS, program *update.Program, failure string) (bool, error) {
	migration, err := store.Prepare(s.path)
	if err != nil {
		return false, err
	}
	defer migration.Close()
	addr := s.addr
	if addr == "" {
		port, err := migration.Port()
		if err != nil {
			return false, err
		}
		addr = address(port)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return false, err
	}
	defer listener.Close()
	device := openwrt.NewForListener(listener.Addr().String())
	// 优先处理上次中断的网段, 再核验管理防火墙和当前端口.
	device.RecoverWiFi(ctx)
	if err := device.EnsureManagementAccess(ctx); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// 升级期间唯一允许的提交顺序为程序、目录同步、数据库. 任何中断都由
	// 固定路径上的程序配合 SQLite 的事务恢复处理, 保留本机最新的已提交数据.
	if err := s.trial.Activate(); err != nil {
		return false, update.ErrStorage
	}
	db, err := migration.Commit()
	if err != nil {
		return false, err
	}
	defer db.Close()
	s.finishUpdate(ctx)

	svc := newService(device.SetManagementPort)
	rt := server.Runtime{Version: version, Updater: program, UpdateFailure: failure, Port: svc.port}
	rt.RetryWiFiEdits = func(ctx context.Context) bool { return device.RetryWiFi(ctx) == openwrt.WiFiRetry }
	rt.ScheduleTraffic = func(ctx context.Context, apply bool, expected string) (openwrt.ArchiveSchedule, error) {
		return device.TrafficSchedule(ctx, s.path, apply, expected)
	}
	if s.addr == "" {
		rt.ChangePort = svc.changePort
	}
	handler := server.NewWithRuntime(device, web, db, rt)
	svc.http.Handler = svc.guard(handler)
	// 在恢复导入之前更新受管 cron 命令, 全程由启动阶段的共享锁保护.
	if err := device.UpgradeRebootGuard(ctx); err != nil {
		reason := "config"
		if errors.Is(err, openwrt.ErrCronConflict) {
			reason = "conflict"
		}
		diagnostics.Warn(ctx, "reboot.guard", "failed", diagnostics.Reason(reason))
	}
	// 交接旧配置所需的写操作在迁移提交之后执行.
	handler.AdoptSystemConfig(ctx)
	s.guard.End()
	stopSessionCleanup := startSessionCleanup(ctx, db.MaintainSessions)
	svc.start(listener)
	tag := version
	if tag == "" {
		tag = "开发版"
	}
	diagnostics.Info(ctx, "service.start", "success", slog.String("version", tag))
	var requested bool
	select {
	case <-ctx.Done():
	case err = <-svc.failed:
	case <-program.Restarting():
		// 在后台更新任务交还文件锁前接手, 一直保护到新程序完成启动.
		err = s.guard.Begin()
		requested = err == nil
	}
	stopSessionCleanup()
	// Shutdown 等待触发更新的请求发送完响应, 再移交进程.
	grace, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	shutdownErr := svc.http.Shutdown(grace)
	handler.WaitForSetup()
	if shutdownErr != nil {
		diagnostics.Error(ctx, "service.stop", "failed", diagnostics.Reason("timeout"))
		return false, shutdownErr
	}
	diagnostics.Info(ctx, "service.stop", "success")
	if !requested || ctx.Err() != nil {
		return false, err
	}
	return true, s.guard.Handoff(func() error { return program.Exec(ctx, db.Snapshot) })
}

func (s startup) finishUpdate(ctx context.Context) {
	if s.trial != nil {
		diagnostics.Info(ctx, "service.restart", "success", slog.String("version", version))
	}
	if s.recovery != nil {
		if s.recovery.Reverted {
			diagnostics.Warn(ctx, "service.recover_old", "success")
		}
		if s.recovery.Resumed {
			diagnostics.Info(ctx, "service.recover_new", "success")
		}
	}
	if err := s.recovery.Finish(s.trial); err != nil {
		diagnostics.Warn(ctx, "service.cleanup", "failed", diagnostics.Reason("storage"))
	}
}
