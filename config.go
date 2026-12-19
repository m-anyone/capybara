package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"

	"capybara/internal/store"
)

func configure(ctx context.Context, db *store.Store, args []string, out io.Writer) error {
	cfg, err := db.Settings(ctx)
	if err != nil {
		return err
	}
	port, err := db.Port(ctx)
	if err != nil {
		return err
	}

	// 使用当前设置作为参数默认值, 单项更新时保留其余配置.
	flags := flag.NewFlagSet("capybara config", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.DurationVar(&cfg.SessionTTL, "session-ttl", cfg.SessionTTL, "会话有效期, 1m 至 72h, 精确到秒")
	flags.IntVar(&cfg.MaxSessions, "max-sessions", cfg.MaxSessions, "最大会话数, 1 至 1024")
	var portSet bool
	flags.Func("port", "运行端口, 1 至 65535 中浏览器允许访问的端口, 服务重启后生效", func(value string) error {
		n, err := strconv.ParseUint(value, 10, 16)
		if err != nil || !store.ValidPort(int(n)) {
			return fmt.Errorf("无效的 HTTP 端口 %q", value)
		}
		port, portSet = int(n), true
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("capybara config 收到多余参数 %q", flags.Arg(0))
	}

	// 单独修改端口时保留会话设置, 同时更新多个选项时一起提交.
	switch {
	case portSet && flags.NFlag() == 1:
		err = db.SetPort(ctx, port)
	case portSet:
		err = db.SetSettingsAndPort(ctx, cfg, port)
	case flags.NFlag() > 0:
		err = db.SetSettings(ctx, cfg)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "session-ttl=%s\nmax-sessions=%d\nport=%d\n", cfg.SessionTTL, cfg.MaxSessions, port)
	return err
}
