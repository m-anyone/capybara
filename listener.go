package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"capybara/internal/openwrt"
)

type service struct {
	http       *http.Server
	listener   net.Listener
	listen     func(int) (net.Listener, error)
	active     atomic.Int32
	failed     chan error
	management func(context.Context, int) error
}

func newService(management func(context.Context, int) error) *service {
	return &service{
		management: management, failed: make(chan error, 1),
		listen: func(port int) (net.Listener, error) { return net.Listen("tcp", address(port)) },
		http: &http.Server{
			ErrorLog:          log.New(httpErrorLog{}, "", 0),
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
			WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
			MaxHeaderBytes: 16 << 10,
		},
	}
}

func address(port int) string {
	return net.JoinHostPort("0.0.0.0", strconv.Itoa(port))
}

func (s *service) port() int { return int(s.active.Load()) }

// 关闭旧监听后, 已建立的 keep-alive 连接仍可能发出后续请求.
// 只接受本地套接字端口与当前管理规则匹配的请求.
func (s *service) guard(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		local := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		if local.Port != s.port() {
			w.Header().Set("Connection", "close")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

func (s *service) start(listener net.Listener) {
	s.listener = listener
	s.active.Store(int32(listener.Addr().(*net.TCPAddr).Port))
	go func() {
		err := s.http.Serve(listener)
		if !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			s.failed <- err
		}
	}()
}

// 调用方持有配置写锁. 在移除旧端口防护前先关入口, 在启用新防护后才开始排队接收连接.
func (s *service) changePort(ctx context.Context, port int, save func(context.Context) error) error {
	probe, err := s.listen(port)
	if err != nil {
		return err
	}
	probe.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	old := s.port()
	s.active.Store(0)
	s.listener.Close()
	if err = s.management(ctx, port); err == nil {
		var next net.Listener
		if next, err = s.listen(port); err == nil {
			if err = save(ctx); err == nil {
				s.start(next)
				return nil
			}
			next.Close()
		}
	}

	// 回滚也要确认实际运行的防火墙. 恢复失败时交给 procd 重新启动.
	if s.management(ctx, old) != nil {
		s.failed <- openwrt.ErrManagementAccess
	} else if previous, listenErr := s.listen(old); listenErr != nil {
		s.failed <- listenErr
	} else {
		s.start(previous)
	}
	return err
}
