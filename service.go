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

func serve(ctx context.Context, addr, path string, db *store.Store, trial *update.Trial, guard *rebootlock.Transition) error {
	web, err := fs.Sub(assets, "web/dist")
	if err != nil {
		return err
	}
	var failure string
	if update.WasRolledBack() {
		failure = "rollback"
		diagnostics.Error(ctx, "service.restart", "failed", diagnostics.Reason("restart"))
	}
	for {
		program := update.NewProgram()
		rt := server.Runtime{Version: version, Updater: program, UpdateFailure: failure}
		restart, err := serveHTTP(ctx, addr, db, web, rt, trial, program.Restarting(), guard)
		if err != nil || !restart || ctx.Err() != nil {
			program.Discard()
			return err
		}
		// exec 成功后内核直接接管. 空间不足或进程切换失败时, 用当前程序恢复管理入口.
		err = guard.Handoff(func() error { return program.Exec(ctx, path, db.Snapshot) })
		program.Discard()
		if ctx.Err() != nil {
			return nil
		}
		trial = nil
		failure = "restart"
		if errors.Is(err, update.ErrStorage) {
			failure = "storage"
		}
		diagnostics.Error(ctx, "service.restart", "failed", diagnostics.Reason(failure))
	}
}

func serveHTTP(ctx context.Context, addr string, db *store.Store, web fs.FS, rt server.Runtime, trial *update.Trial, restart <-chan struct{}, guard *rebootlock.Transition) (bool, error) {
	fixed := addr != ""
	if !fixed {
		port, err := db.Port(ctx)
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
	if err := device.EnsureManagementAccess(ctx); err != nil {
		return false, err
	}
	svc := newService(device.SetManagementPort)
	rt.Port = svc.port
	if !fixed {
		rt.ChangePort = svc.changePort
	}
	handler := server.NewWithRuntime(device, web, db, rt)
	svc.http.Handler = svc.guard(handler)
	// 只在启动时交接旧配置. 周期任务和网络事件由 OpenWrt 处理.
	handler.AdoptSystemConfig(ctx)
	if err := trial.Commit(); err != nil {
		return false, err
	}
	if trial != nil {
		diagnostics.Info(ctx, "service.restart", "success", slog.String("version", version))
	}
	guard.End()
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
	case <-restart:
		// 在后台更新任务交还文件锁前接手, 一直保护到新程序完成启动.
		err = guard.Begin()
		requested = err == nil
	}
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
	return requested, err
}
