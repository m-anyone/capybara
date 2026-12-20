package openwrt

import (
	"context"
	"errors"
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

// 同时识别注释、重复和被改写的任务. 版本中只包含影响归档的行.
func trafficCronLines(body string) []string {
	var lines []string
	for line := range strings.SplitSeq(body, "\n") {
		if strings.Contains(line, "# capybara-traffic") ||
			(strings.Contains(line, "/usr/bin/capybara") && strings.Contains(line, "archive-traffic")) {
			lines = append(lines, line)
		}
	}
	return lines
}

func trafficCronEntry(body string) (string, error) {
	lines := trafficCronLines(body)
	if len(lines) == 0 {
		return "", nil
	}
	path, prefix := strings.CutPrefix(lines[0], trafficCronPrefix)
	path, suffix := strings.CutSuffix(path, trafficCronSuffix)
	if len(lines) > 1 || !prefix || !suffix || !validTrafficPath(path) {
		return "", ErrCronConflict
	}
	return lines[0], nil
}

type archiveCron struct {
	file  cronFile
	state cronState
	task  string
}

func (m cronManager) inspectTraffic(ctx context.Context, target archiveTarget, expected string, job *archiveCron) (ArchiveSchedule, error) {
	var err error
	job.file, err = readCronFile(m.path)
	if errors.Is(err, ErrCronConflict) {
		return archiveIssue("conflict", expected, target)
	}
	if err != nil {
		return archiveReadFailure(ctx, err)
	}
	job.task = trafficCronPrefix + target.Path + trafficCronSuffix
	lines := trafficCronLines(job.file.body)
	// 另一数据库的任务也属于冲突. 自动重试和页面修复都保留管理员的配置.
	if len(lines) > 1 || len(lines) == 1 && lines[0] != job.task {
		return archiveIssue("conflict", expected, target, lines)
	}
	job.state, err = m.state(ctx, "/usr/bin/capybara", "/usr/bin/logger")
	if errors.Is(err, ErrCronMissing) {
		return archiveIssue("missing", expected, target, lines)
	}
	if err != nil {
		return archiveReadFailure(ctx, err)
	}
	var reason string
	switch {
	case len(lines) == 0:
		reason = "absent"
	case !job.state.running:
		reason = "stopped"
	case !job.state.enabled:
		reason = "disabled"
	default:
		return ArchiveSchedule{}, nil
	}
	return archiveIssue(reason, expected, target, lines, job.state.running, job.state.enabled)
}

func (m cronManager) ensureTraffic(ctx context.Context, target archiveTarget, apply bool, expected string) (ArchiveSchedule, error) {
	if !validTrafficPath(target.Path) {
		return archiveIssue("config", expected, target)
	}
	unlock, err := lockCron(ctx)
	if err != nil {
		return archiveReadFailure(ctx, err)
	}
	defer unlock()
	var job archiveCron
	issue, err := m.inspectTraffic(ctx, target, expected, &job)
	repairable := issue.Reason == "absent" || issue.Reason == "stopped" || issue.Reason == "disabled"
	if err != nil || !apply || !repairable {
		return issue, err
	}
	next := job.file
	if issue.Reason == "absent" {
		next.exists = true
		if next.body != "" && !strings.HasSuffix(next.body, "\n") {
			next.body += "\n"
		}
		next.body += job.task + "\n"
	}
	commitErr := m.commit(ctx, job.file, next, job.state, true)
	if errors.Is(commitErr, ErrCronRollback) {
		// 回滚失败后需要重新读取现场, 下一次修复以用户重新核对的状态为准.
		failed, _ := archiveIssue("rollback", "", issue.Revision)
		return failed, commitErr
	}
	if commitErr != nil && !errors.Is(commitErr, ErrCronConflict) {
		// 回滚成功后沿用原快照, 下一次重试必须先核对原计划和服务状态.
		issue.Reason = "apply"
		return issue, commitErr
	}
	// 核对任务, 运行状态和自启. 检测到同时发生的外部编辑时, 交由用户再次确认.
	current, err := m.inspectTraffic(ctx, target, "", &job)
	if err != nil {
		issue.Reason = "apply"
		return issue, err
	}
	// 原子替换前若只有无关任务变化, 下次重试从最新任务表追加归档计划.
	if errors.Is(commitErr, ErrCronConflict) && current.Revision == issue.Revision {
		issue.Reason = "apply"
		return issue, commitErr
	}
	if current.Reason != "" {
		return current, ErrTrafficSetupChanged
	}
	return ArchiveSchedule{}, nil
}
