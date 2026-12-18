package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/server"
	"capybara/internal/store"
)

// 前端和后端以同一个可执行文件部署到 OpenWrt.
//
//go:embed web/dist
var assets embed.FS

func main() {
	addr := flag.String("listen", "0.0.0.0:8080", "HTTP listen address")
	dbPath := flag.String("db", store.DefaultPath, "SQLite database file in a private directory")
	flag.Parse()
	if err := run(*addr, *dbPath, flag.Args()); err != nil {
		log.Fatal(err)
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
	device := openwrt.NewForListener(addr)
	handler := server.New(device, web, db)
	srv := &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	// 定时任务随服务启动, 退出时等待任务停止后再关闭数据库.
	var tasks sync.WaitGroup
	tasks.Go(func() { handler.RunRebootPlan(ctx) })
	tasks.Go(func() { handler.RunDeviceLimits(ctx) })
	defer func() {
		stop()
		tasks.Wait()
	}()
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		grace, cancel := context.WithTimeout(context.Background(), 65*time.Second)
		defer cancel()
		if err := srv.Shutdown(grace); err != nil {
			log.Println(err)
		}
		close(done)
	}()
	log.Printf("Capybara listening on %s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	handler.WaitForSetup()
	return nil
}
