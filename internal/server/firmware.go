package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"capybara/internal/diagnostics"
	"capybara/internal/firmware"
	"capybara/internal/openwrt"
)

// 系统固件和卡皮巴拉的版本与重启流程独立. 镜像路径和设备指纹仅由服务端保管.
type FirmwareUpdater interface {
	Inspect(context.Context) (firmware.Device, error)
	Latest(context.Context, firmware.Device) (string, error)
	Setup(context.Context, firmware.Device) error
	Download(context.Context, firmware.Device, string, func(firmware.Progress)) (firmware.Image, error)
	Install(context.Context, firmware.Device, firmware.Image) error
	Cleanup(firmware.Image)
}

type firmwareStatus struct {
	Current    string `json:"current"`
	Latest     string `json:"latest,omitempty"`
	State      string `json:"state"`
	Revision   string `json:"revision"`
	NeedsSetup bool   `json:"needsSetup"`
	Size       int64  `json:"size,omitempty"`
	QueueAhead *int   `json:"queueAhead,omitempty"`
	RootBytes  uint64 `json:"rootBytes,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// 每次动作开始和完成都更换版本, 即使重新下载相同的固件也要重新确认.
func firmwareRevision() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func (a *api) firmwareUpdate(w http.ResponseWriter, r *http.Request) {
	if !a.authorizeUpdate(w, r) {
		return
	}
	if r.Method == http.MethodGet {
		status, err := a.firmware.read(r.Context(), a.runtime.Firmware)
		if err != nil {
			failure(w, err)
			return
		}
		writeJSON(w, status)
		return
	}
	var action, expected string
	if !readObject(w, r, 256, map[string]any{"action": &action, "expected": &expected}) {
		return
	}
	mode, ok := firmwareModes[action]
	if !ok || !openwrt.ValidRevision(expected) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	setAction(w, "system.firmware_"+action)
	status, code := a.startFirmware(w, r.Context(), mode, action, expected)
	if code != http.StatusAccepted {
		w.WriteHeader(code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(status)
}

var firmwareModes = map[string]activityMode{
	"check": sharedChange, "setup": packageChange, "download": packageChange, "install": firmwareInstall,
}

func (s *firmwareStatus) begin(action string) bool {
	switch {
	case action == "check":
		s.State, s.Latest, s.Size = "checking", "", 0
	case action == "setup" && s.State == "available" && s.NeedsSetup:
		s.State = "installingTool"
	case action == "download" && s.State == "available" && !s.NeedsSetup:
		s.State = "downloading"
	case action == "install" && s.State == "ready":
		s.State = "installing"
	default:
		return false
	}
	s.Revision, s.Reason = firmwareRevision(), ""
	return true
}

func (a *api) startFirmware(w http.ResponseWriter, ctx context.Context, mode activityMode, action, expected string) (firmwareStatus, int) {
	job := &a.firmware
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.stopping || job.active() {
		return firmwareStatus{}, http.StatusLocked
	}
	finish := a.beginActivity(w, mode)
	if finish == nil {
		return firmwareStatus{}, http.StatusLocked
	}
	// 在相应写锁内重读设备和软件包, 过期的弹窗只能触发前端重新加载.
	defer func() {
		if finish != nil {
			finish()
		}
	}()
	updater := a.runtime.Firmware
	if err := job.inspect(ctx, updater); err != nil {
		return firmwareStatus{}, http.StatusServiceUnavailable
	}
	status := job.status
	if expected != status.Revision {
		return firmwareStatus{}, http.StatusPreconditionFailed
	}
	if status.State == "unsupported" {
		return firmwareStatus{}, http.StatusUnprocessableEntity
	}
	if !status.begin(action) {
		return firmwareStatus{}, http.StatusPreconditionFailed
	}
	if action == "install" {
		if pending := a.firmwarePending(); pending != "" {
			w.Header().Set("X-Capybara-Firmware-Pending", pending)
			return firmwareStatus{}, http.StatusLocked
		}
	}
	job.status, job.done = status, make(chan struct{})
	job.finish, finish = finish, nil
	ctx, job.cancel = context.WithCancel(context.WithoutCancel(ctx))
	diagnostics.Info(ctx, "system.firmware_"+action, "started")
	go job.run(ctx, updater, action, job.firmwareState)
	return status, http.StatusAccepted
}

// 调用时已独占活动锁. 配置恢复和程序切换可能涉及多份文件, 先让它们完成再制作备份.
func (a *api) firmwarePending() string {
	if len(a.recoveryStatus().Tasks) != 0 {
		return "recovery"
	}
	a.updates.mu.Lock()
	defer a.updates.mu.Unlock()
	if a.updates.status.State == "ready" || a.updates.status.State == "restarting" {
		return "update"
	}
	if updater, ok := a.runtime.Updater.(interface{ HasStaged() bool }); ok && updater.HasStaged() {
		return "update"
	}
	return ""
}
