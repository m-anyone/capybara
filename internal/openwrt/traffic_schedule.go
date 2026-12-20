package openwrt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// 启动时只依赖已经提交的 UCI 配置, 允许 procd 稍后再拉起 nlbwmon.
// 卡皮巴拉从初版开始就在专用目录设置 database_generations=0, 避免提前轮换.
const trafficScheduleCode = nlbwCursor + `
printf("%J", {
	dir: cfg.get("nlbwmon", id, "database_directory"),
	generations: cfg.get("nlbwmon", id, "database_generations"),
	interval
});
`

func (c *Client) ScheduleTraffic(ctx context.Context, dbPath string) error {
	managed, err := c.trafficManaged(ctx)
	if err != nil || !managed {
		return err
	}
	path, err := filepath.Abs(dbPath)
	if err != nil || !persistentTrafficTarget(path) {
		return ErrTrafficConfig
	}
	return c.EnsureTrafficCron(ctx, path)
}

func (c *Client) trafficManaged(ctx context.Context) (bool, error) {
	if err := c.nlbwExecutable(nlbwPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	var cfg struct{ Dir, Generations, Interval string }
	if err := c.runUCIScript(ctx, trafficScheduleCode, nil, &cfg); err != nil {
		return false, err
	}
	if !managedTrafficDir(cfg.Dir) || !dailyInterval(cfg.Interval) {
		return false, nil
	}
	if cfg.Generations != "0" {
		return false, ErrTrafficConfig
	}
	return true, nil
}

// OpenWrt 的 /tmp 和默认 /var 使用 tmpfs. 只有持久化数据库才能接管历史流量.
func persistentTrafficTarget(path string) bool {
	return validTrafficPath(path) && persistentTrafficFS(path)
}

func persistentTrafficFS(path string) bool {
	const tmpfs, ramfs = 0x01021994, 0x858458f6
	var fs syscall.Statfs_t
	return syscall.Statfs(path, &fs) == nil && uint32(fs.Type) != tmpfs && uint32(fs.Type) != ramfs
}

// 手工执行和 cron 使用相同的目标库. 过期命令或临时数据库保留原始文件.
func CheckTrafficTarget(path string) error {
	if !persistentTrafficTarget(path) {
		return ErrTrafficConfig
	}
	file, err := readCronFile(RootCrontabPath)
	if err != nil {
		return err
	}
	entry, err := trafficCronEntry(file.body)
	if err != nil || entry != trafficCronPrefix+path+trafficCronSuffix {
		return ErrTrafficConfig
	}
	return nil
}
