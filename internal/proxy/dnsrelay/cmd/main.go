// 独立程序由 OpenWrt procd 管理, 只读取代理自己的运行时策略.
package main

import (
	"context"
	"os"
	"time"

	"capybara/internal/proxy/dnsrelay"
	"capybara/internal/proxy/meter"
)

func main() {
	ctx := context.Background()
	if len(os.Args) == 3 {
		// network.uc 持有网络变更锁, 只允许固定的计数器初始化及清理操作.
		action := map[string]func(context.Context, string) error{"meter-prepare": meter.Prepare, "meter-stop": meter.Shutdown}[os.Args[1]]
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if action == nil || action(ctx, os.Args[2]) != nil {
			os.Exit(1)
		}
		return
	}
	const root, dir = "/opt/capybara-proxy", "/var/run/capybara-proxy"
	go meter.Watch(ctx, root, dir)
	if err := dnsrelay.RunAt(ctx, root, dir); err != nil {
		os.Exit(1)
	}
}
