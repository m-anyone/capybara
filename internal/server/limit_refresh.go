package server

import (
	"context"
	"log"
	"time"
)

// 启动时恢复限速. 网桥重建或防火墙重载后, 核对当前接口并修复丢失的规则.
func (a *api) RunDeviceLimits(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if a.migration.TryRLock() {
				check, cancel := context.WithTimeout(ctx, 12*time.Second)
				err := a.router.RefreshDeviceLimits(check)
				cancel()
				a.migration.RUnlock()
				if err != nil && ctx.Err() == nil && !failed {
					log.Print("device limits: refresh failed, retrying in 30s")
				}
				failed = err != nil
			}
			timer.Reset(30 * time.Second)
		}
	}
}
