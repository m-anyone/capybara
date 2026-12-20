package server

import (
	"context"
	"errors"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/openwrt"
)

const archivePath = sessionPath + "/traffic-archive"

type archiveIssue struct {
	openwrt.ArchiveSchedule
	Retrying bool `json:"retrying"`
}

// 设备共用一份检查结果. 状态由 trafficTask.mu 保护, 执行系统命令时释放锁.
type archiveMonitor struct {
	status   setupStatus
	issue    *archiveIssue
	expected string
	retries  systemRetries
	next     time.Time
	probe    chan struct{}
	cancel   context.CancelFunc
}

func (m *archiveMonitor) cancelProbe() {
	if m.cancel != nil {
		m.cancel()
	}
}

// 仅在查看设备时定期检查系统实际状态. 查询立即返回上次结果, 后台检查只读.
func (a *api) archiveIssue(ctx context.Context) *archiveIssue {
	if a.runtime.ScheduleTraffic == nil {
		return nil
	}
	job := &a.setup
	job.mu.Lock()
	defer job.mu.Unlock()
	m := &job.archive
	if !job.stopping && job.done == nil && m.probe == nil && !time.Now().Before(m.next) &&
		(m.issue == nil || !m.issue.Retrying) {
		check, cancel := context.WithCancel(context.WithoutCancel(ctx))
		m.probe, m.cancel = make(chan struct{}), cancel
		go func() {
			defer cancel()
			a.checkSchedule(check, false, "")
			job.mu.Lock()
			done := m.probe
			m.probe, m.cancel = nil, nil
			close(done)
			job.mu.Unlock()
		}()
	}
	return m.issue
}

func archiveReason(reason string) string {
	if reason == "unavailable" || reason == "timeout" {
		return reason
	}
	return "archive_" + reason
}

// 首次故障、原因改变和恢复各记录一次. 保留写入前的版本, 短暂读取失败也沿用该版本.
func (m *archiveMonitor) record(ctx context.Context, state openwrt.ArchiveSchedule, expected string, retry bool) {
	m.next = time.Now().Add(time.Minute)
	if state.Reason == "" {
		if m.issue != nil {
			diagnostics.Info(ctx, "traffic.schedule", "recovered")
		}
		m.issue, m.expected = nil, ""
		return
	}
	if m.issue == nil || state.Reason != m.issue.Reason || retry != m.issue.Retrying {
		result := "failed"
		if retry {
			result = "retry"
		}
		diagnostics.Warn(ctx, "traffic.schedule", result, diagnostics.Reason(archiveReason(state.Reason)))
	}
	m.issue = &archiveIssue{ArchiveSchedule: state, Retrying: retry}
	m.expected = state.Revision
	if state.Reason == "timeout" || state.Reason == "unavailable" {
		m.expected = expected
	}
}

func (a *api) checkSchedule(parent context.Context, apply bool, expected string) (setupStatus, bool) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	state, err := a.runtime.ScheduleTraffic(ctx, apply, expected)
	changed := errors.Is(err, openwrt.ErrTrafficSetupChanged)
	retry := apply && !changed && (state.Reason == "apply" || state.Reason == "timeout" || state.Reason == "unavailable")
	job := &a.setup
	job.mu.Lock()
	defer job.mu.Unlock()
	// 取消的只读检查应丢弃结果. 安装期限耗尽时仍需记录归档超时并安排重试.
	if errors.Is(parent.Err(), context.Canceled) || job.stopping {
		return setupStatus{State: "changed"}, false
	}
	if !apply && job.archive.issue != nil && job.archive.issue.Retrying &&
		(state.Reason == "timeout" || state.Reason == "unavailable") {
		// 手动复查仍不可读时, 保留之前已授权的自动重试和原版本.
		retry, expected = true, job.archive.expected
	}
	job.archive.record(ctx, state, expected, retry)
	if changed {
		return setupStatus{State: "changed"}, false
	}
	if state.Reason != "" {
		return setupStatus{State: "failed", Reason: state.Reason, RequestID: diagnostics.RequestID(ctx)}, retry
	}
	return setupStatus{State: "success"}, false
}
