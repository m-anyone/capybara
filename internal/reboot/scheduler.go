// Package reboot 按路由器本地时间执行 SQLite 中的重启计划.
package reboot

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"capybara/internal/store"
)

type router interface {
	LocalTime(context.Context) (time.Time, error)
	Reboot(context.Context) error
}

func Run(ctx context.Context, db *store.Store, device router, settings sync.Locker) {
	// 每轮重新对齐下一分钟, 设备开机或校时后从下一个整分钟开始检查.
	for {
		now := time.Now()
		timer := time.NewTimer(now.Truncate(time.Minute).Add(time.Minute).Sub(now))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			// 导入完成后再读取重启计划和时区, 避免在恢复过程中重启.
			settings.Lock()
			err := check(ctx, db, device)
			settings.Unlock()
			if err != nil && ctx.Err() == nil {
				log.Printf("reboot schedule: %v", err)
			}
		}
	}
}

func check(ctx context.Context, db *store.Store, device router) error {
	plan, err := db.RebootPlan(ctx)
	if err != nil || !plan.Enabled {
		return err
	}
	local, err := device.LocalTime(ctx)
	if err != nil {
		return fmt.Errorf("read router time: %w", err)
	}
	// 提交执行记录后才发起重启. 即使系统重启或调用失败, 同一时刻也只尝试一次.
	due, err := db.ClaimReboot(ctx, local)
	if err != nil || !due {
		return err
	}
	log.Printf("scheduled reboot at %s", local.Format(time.RFC3339))
	if err := device.Reboot(ctx); err != nil {
		return fmt.Errorf("request reboot: %w", err)
	}
	return nil
}
