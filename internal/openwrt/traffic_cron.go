package openwrt

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	trafficCronPrefix = "15 3 * * * /usr/bin/capybara -db '"
	trafficCronSuffix = `' archive-traffic 2>&1 | /usr/bin/logger -p user.info -t "capybara[$$]" # capybara-traffic-v1`
)

// cron 以 root 运行. 路径允许普通文件名和空格, 并作为单个带引号的参数传给独立命令.
var trafficPath = regexp.MustCompile(`^/[\pL\pN ._/-]+$`)

func validTrafficPath(path string) bool {
	return len(path) <= 512 && trafficPath.MatchString(path) && filepath.Clean(path) == path
}

// 逐字校验调度时间, 命令和日志管道. 只有完整且唯一的受管行才可更新数据库路径.
func trafficCronEntry(body string) (string, error) {
	var found string
	for line := range strings.SplitSeq(body, "\n") {
		if !strings.Contains(line, "# capybara-traffic") &&
			!(strings.Contains(line, "/usr/bin/capybara") && strings.Contains(line, "archive-traffic")) {
			continue
		}
		path, prefix := strings.CutPrefix(line, trafficCronPrefix)
		path, suffix := strings.CutSuffix(path, trafficCronSuffix)
		if found != "" || !prefix || !suffix || !validTrafficPath(path) {
			return "", ErrCronConflict
		}
		found = line
	}
	return found, nil
}

func (c *Client) EnsureTrafficCron(ctx context.Context, dbPath string) error {
	return (cronManager{c, RootCrontabPath}).ensureTraffic(ctx, dbPath)
}

func (m cronManager) ensureTraffic(ctx context.Context, dbPath string) error {
	if !validTrafficPath(dbPath) {
		return ErrCronConflict
	}
	unlock, err := lockCron(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	old, err := readCronFile(m.path)
	if err != nil {
		return err
	}
	entry, err := trafficCronEntry(old.body)
	if err != nil {
		return err
	}
	next := cronFile{body: old.body, exists: true}
	task := trafficCronPrefix + dbPath + trafficCronSuffix
	if entry != "" {
		next.body = strings.Replace(old.body, entry, task, 1)
	} else {
		if next.body != "" && !strings.HasSuffix(next.body, "\n") {
			next.body += "\n"
		}
		next.body += task + "\n"
	}
	state, err := m.state(ctx, "/usr/bin/capybara", "/usr/bin/logger")
	if err != nil {
		return err
	}
	if err := m.commit(ctx, old, next, state, true); err != nil {
		return err
	}
	// 重载期间管理员可能同步编辑任务表. 仅核对归档任务, 保留并发修改.
	installed, err := readCronFile(m.path)
	if err != nil {
		return err
	}
	if entry, err := trafficCronEntry(installed.body); err != nil || entry != task {
		return ErrCronConflict
	}
	return nil
}
