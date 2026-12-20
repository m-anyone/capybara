package server

import (
	"context"

	"capybara/internal/openwrt"
)

type recoveryTask struct {
	ID    string   `json:"id"`
	State string   `json:"state"`
	Steps []string `json:"steps,omitempty"`
}

type recoveryReport struct {
	Revision string         `json:"revision"`
	Tasks    []recoveryTask `json:"tasks"`
	version  uint64
}

// 只复制调度状态. SQLite 和归档任务的读取在锁外完成, 避免与写入完成时的唤醒互锁.
func (a *api) recoveryStatus(ctx context.Context) recoveryReport {
	q := &a.recovery
	q.mu.Lock()
	report := recoveryReport{version: q.version, Tasks: []recoveryTask{}}
	var states [recoveryCount]string
	for i := range q.jobs {
		switch {
		case q.jobs[i].cancel != nil:
			states[i] = "running"
		case q.jobs[i].timer != nil || q.jobs[i].ready:
			states[i] = "waiting"
		}
	}
	q.mu.Unlock()
	if a.importBlocked.Load() && states[recoverImport] != "running" {
		states[recoverImport] = "blocked"
	}
	if a.updateBlocked.Load() && states[recoverUpdate] == "" {
		states[recoverUpdate] = "blocked"
	}
	if a.runtime.WiFiRecoveryStatus != nil && states[recoverWiFi] != "running" {
		switch a.runtime.WiFiRecoveryStatus() {
		case openwrt.WiFiBlocked:
			states[recoverWiFi] = "blocked"
		case openwrt.WiFiRecovered:
			states[recoverWiFi] = ""
		}
	}
	for id, state := range states {
		if state == "" {
			continue
		}
		task := recoveryTask{ID: recoveryNames[id], State: state}
		switch recoveryKind(id) {
		case recoverImport:
			mask, exists, err := a.db.ConfigImportStatus(ctx)
			if err == nil && !exists && state == "waiting" {
				continue
			}
			for step, name := range [importStepCount]string{
				importHostsStep: "hosts", importHostnameStep: "hostname", importTimezoneStep: "timezone", importPlanStep: "reboot",
			} {
				if mask&(1<<step) != 0 {
					task.Steps = append(task.Steps, name)
				}
			}
		case recoverArchive:
			// 归档任务还可从设备详情完成修复, 以实时告警过滤已经失效的计时器.
			a.setup.mu.Lock()
			issue := a.setup.archive.issue
			a.setup.mu.Unlock()
			if state != "running" && (issue == nil || !issue.Retrying) {
				continue
			}
		}
		report.Tasks = append(report.Tasks, task)
	}
	report.Revision = openwrt.Revision([]any{report.version, report.Tasks})
	return report
}
