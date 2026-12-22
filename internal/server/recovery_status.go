package server

import "capybara/internal/openwrt"

type recoveryTask struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

type recoveryReport struct {
	Revision string         `json:"revision"`
	Tasks    []recoveryTask `json:"tasks"`
	version  uint64
}

// 只复制调度状态. 归档任务的读取在锁外完成, 避免与写入完成时的唤醒互锁.
func (a *api) recoveryStatus() recoveryReport {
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
	if a.updateBlocked.Load() && states[recoverUpdate] == "" {
		states[recoverUpdate] = "blocked"
	}
	if a.migrationBlocked.Load() && states[recoverInstallation] == "" {
		states[recoverInstallation] = "blocked"
	}
	if a.deviceNameBlocked.Load() && states[recoverDeviceName] == "" {
		states[recoverDeviceName] = "blocked"
	}
	if a.deviceIPBlocked.Load() && states[recoverDeviceIP] == "" {
		states[recoverDeviceIP] = "blocked"
	}
	if a.tasksBlocked.Load() && states[recoverTasks] == "" {
		states[recoverTasks] = "blocked"
	}
	if a.proxyBlocked.Load() && states[recoverProxy] == "" {
		states[recoverProxy] = "blocked"
	}
	if a.dohBlocked.Load() && states[recoverDoH] == "" {
		states[recoverDoH] = "blocked"
	}
	if a.cleanupBlocked.Load() && states[recoverDeviceCleanup] == "" {
		states[recoverDeviceCleanup] = "blocked"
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
		if recoveryKind(id) == recoverArchive {
			// 归档任务还可从设备详情完成修复, 以实时告警过滤已经失效的计时器.
			a.setup.mu.Lock()
			issue := a.setup.archive.issue
			a.setup.mu.Unlock()
			if state != "running" && (issue == nil || !issue.Retrying) {
				continue
			}
		}
		report.Tasks = append(report.Tasks, recoveryTask{ID: recoveryNames[id], State: state})
	}
	report.Revision = openwrt.Revision([]any{report.version, report.Tasks})
	return report
}
