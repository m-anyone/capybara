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

// ArchiveSchedule 只对外提供故障码和版本. 正常及采用自定义保留策略时返回零值.
type ArchiveSchedule struct {
	Reason   string `json:"reason"`
	Revision string `json:"revision"`
}

type archiveTarget struct{ Dir, Generations, Interval, Path string }

// TrafficSchedule 与 nlbwmon 配置写入串行. 启动和安装时确认受管计划,
// 页面修复和延迟重试时携带原版本, 只读检查仅返回实际状态.
func (c *Client) TrafficSchedule(ctx context.Context, dbPath string, apply bool, expected string) (ArchiveSchedule, error) {
	select {
	case trafficWrites <- struct{}{}:
		defer func() { <-trafficWrites }()
	case <-ctx.Done():
		return archiveReadFailure(ctx, ctx.Err())
	}
	target, err := c.trafficSource(ctx)
	if err != nil {
		return archiveReadFailure(ctx, err)
	}
	if target.Dir == "" {
		return ArchiveSchedule{}, nil
	}
	target.Path, err = filepath.Abs(dbPath)
	if err != nil || dbPath == "" || target.Generations != "0" || !persistentTrafficTarget(target.Path) {
		return archiveIssue("config", expected, target)
	}
	return (cronManager{c, RootCrontabPath}).ensureTraffic(ctx, target, apply, expected)
}

func (c *Client) trafficSource(ctx context.Context) (archiveTarget, error) {
	if err := c.nlbwExecutable(nlbwPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return archiveTarget{}, nil
		}
		return archiveTarget{}, err
	}
	var cfg archiveTarget
	if err := c.runUCIScript(ctx, trafficScheduleCode, nil, &cfg); err != nil {
		return archiveTarget{}, err
	}
	if !managedTrafficDir(cfg.Dir) || !dailyInterval(cfg.Interval) {
		return archiveTarget{}, nil
	}
	return cfg, nil
}

func archiveIssue(reason, expected string, fields ...any) (ArchiveSchedule, error) {
	issue := ArchiveSchedule{Reason: reason, Revision: Revision([]any{reason, fields})}
	if expected != "" && expected != issue.Revision {
		return issue, ErrTrafficSetupChanged
	}
	return issue, nil
}

// 读取中断时缺少完整的目标快照. 此版本只允许重新检查, 避免授权未知的配置变更.
func archiveReadFailure(ctx context.Context, err error) (ArchiveSchedule, error) {
	reason := "unavailable"
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		reason = "timeout"
	}
	issue, _ := archiveIssue(reason, "")
	return issue, err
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
