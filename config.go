package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"capybara/internal/store"
)

func configure(ctx context.Context, db *store.Store, args []string, out io.Writer) error {
	cfg, err := db.Settings(ctx)
	if err != nil {
		return err
	}

	// 使用当前设置作为参数默认值, 单项更新时保留其余配置.
	flags := flag.NewFlagSet("capybara config", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.DurationVar(&cfg.SessionTTL, "session-ttl", cfg.SessionTTL, "会话有效期, 1m 至 72h, 精确到秒")
	flags.IntVar(&cfg.MaxSessions, "max-sessions", cfg.MaxSessions, "最大会话数, 1 至 1024")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("capybara config 收到多余参数 %q", flags.Arg(0))
	}

	// 按显式传入的参数数目决定是否写入, 让存储层统一校验包含零值的更新.
	if flags.NFlag() > 0 {
		if err := db.SetSettings(ctx, cfg); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "session-ttl=%s\nmax-sessions=%d\n", cfg.SessionTTL, cfg.MaxSessions)
	return err
}
