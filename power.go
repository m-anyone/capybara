package main

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

type bootSource interface {
	BootInfo(context.Context) (openwrt.BootInfo, error)
}

// 仅在 OpenWrt 的 shutdown 钩子中保存即将丢失的历史. 关机时间取自进入关机流程时的设备时钟.
func recordShutdown(db *store.Store, device bootSource) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := device.BootInfo(ctx)
	if err != nil {
		return err
	}
	return db.RecordShutdown(ctx, info.ID, info.Started, info.Now)
}
