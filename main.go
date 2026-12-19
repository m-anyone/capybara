package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
	"capybara/internal/server"
	"capybara/internal/store"
)

// 前端和后端以同一个可执行文件部署到 OpenWrt.
//
//go:embed web/dist
var assets embed.FS

// 发布构建与侧边栏共用同一个版本标签.
var version string

func main() {
	addr := flag.String("listen", "0.0.0.0:8080", "HTTP listen address")
	dbPath := flag.String("db", store.DefaultPath, "SQLite database file in a private directory")
	flag.Parse()
	if err := run(*addr, *dbPath, flag.Args()); err != nil {
		if flag.NArg() > 0 && flag.Arg(0) != "record-shutdown" {
			fmt.Fprintln(os.Stderr, err)
		} else {
			reason := "database"
			var network *net.OpError
			if errors.As(err, &network) {
				reason = "listener"
			}
			if errors.Is(err, openwrt.ErrManagementAccess) {
				reason = "management"
			}
			if flag.NArg() > 0 {
				reason = "unavailable"
			}
			diagnostics.Error(context.Background(), "service.fatal", "failed", diagnostics.Reason(reason))
		}
		os.Exit(1)
	}
}

func run(addr, path string, args []string) error {
	shutdown := len(args) == 1 && args[0] == "record-shutdown"
	if len(args) > 0 && args[0] != "config" && !shutdown {
		return errors.New("usage: capybara [-db path] [-listen address] [config [options] | record-shutdown]")
	}
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if shutdown {
		return recordShutdown(db, openwrt.New())
	}
	if len(args) > 0 {
		return configure(context.Background(), db, args[1:], os.Stdout)
	}
	web, err := fs.Sub(assets, "web/dist")
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	device := openwrt.NewForListener(listener.Addr().String())
	if err := device.EnsureManagementAccess(ctx); err != nil {
		listener.Close()
		return err
	}
	handler := server.New(device, web, db)
	srv := &http.Server{
		Addr: addr, Handler: handler, ErrorLog: log.New(httpErrorLog{}, "", 0),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	// 只在启动时交接旧配置. 周期任务和网络事件由 OpenWrt 处理.
	handler.AdoptSystemConfig(ctx)
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		grace, cancel := context.WithTimeout(context.Background(), 65*time.Second)
		defer cancel()
		done <- srv.Shutdown(grace)
	}()
	tag := version
	if tag == "" {
		tag = "开发版"
	}
	diagnostics.Info(ctx, "service.start", "success", slog.String("version", tag))
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	shutdownErr := <-done
	handler.WaitForSetup()
	if shutdownErr != nil {
		diagnostics.Error(ctx, "service.stop", "failed", diagnostics.Reason("timeout"))
	} else {
		diagnostics.Info(ctx, "service.stop", "success")
	}
	return nil
}

// net/http 的底层报错可能包含对端输入. 仅写入固定故障码.
type httpErrorLog struct{}

func (httpErrorLog) Write(data []byte) (int, error) {
	diagnostics.Error(context.Background(), "http.request", "failed", diagnostics.Reason("response"))
	return len(data), nil
}
