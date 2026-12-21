package server

import (
	"context"
	"errors"
	"sync"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/firmware"
)

type firmwareState struct {
	status firmwareStatus
	device firmware.Device
	image  firmware.Image
}

type firmwareTask struct {
	mu sync.Mutex
	firmwareState
	done     chan struct{}
	cancel   context.CancelFunc
	finish   func()
	stopping bool
}

func (job *firmwareTask) active() bool {
	return job.done != nil || job.status.State == "installing"
}

func (job *firmwareTask) read(ctx context.Context, updater FirmwareUpdater) (firmwareStatus, error) {
	job.mu.Lock()
	defer job.mu.Unlock()
	if !job.active() && !job.stopping {
		if err := job.inspect(ctx, updater); err != nil {
			return firmwareStatus{}, err
		}
	}
	return job.status, nil
}

// 只读探测. 设备或软件包发生变化后, 旧镜像由下次主动检查或服务退出时清理.
func (job *firmwareTask) inspect(ctx context.Context, updater FirmwareUpdater) error {
	device := firmware.Device{Unsupported: "当前环境缺少 OpenWrt 固件更新支持"}
	if updater != nil {
		var err error
		device, err = updater.Inspect(ctx)
		if err != nil {
			return err
		}
	}
	if job.status.Revision == "" || device != job.device {
		job.device = device
		previous := job.status
		job.status = firmwareStatus{Current: device.Current, NeedsSetup: device.NeedsSetup, RootBytes: device.RootBytes(), State: "idle", Revision: firmwareRevision()}
		if device.Unsupported != "" {
			job.status.State, job.status.Reason = "unsupported", device.Unsupported
		} else if previous.State == "failed" && previous.Current == device.Current {
			// 软件包变化也可能是刚才操作失败的原因. 首次轮询应展示失败说明.
			job.status.State, job.status.Reason = "failed", previous.Reason
		}
	}
	return nil
}

func (s *firmwareState) discard(updater FirmwareUpdater) {
	if s.image.Version != "" {
		updater.Cleanup(s.image)
		s.image = firmware.Image{}
	}
}

// 后台任务独立持有启动时的设备和镜像快照. 轮询期间只发布下载字节数和最终结果.
func (job *firmwareTask) run(ctx context.Context, updater FirmwareUpdater, action string, s firmwareState) {
	start := time.Now()
	var err error
	switch action {
	case "check":
		s.discard(updater)
		s.status.Latest, err = updater.Latest(ctx, s.device)
		s.status.State = "available"
		if s.status.Latest == s.device.Current {
			s.status.State = "current"
		}
	case "setup":
		err = updater.Setup(ctx, s.device)
		if err == nil {
			var current firmware.Device
			current, err = updater.Inspect(ctx)
			if err == nil && (current.Current != s.status.Current || current.NeedsSetup || current.Unsupported != "") {
				err = errors.New("owut unavailable after setup")
			}
			if err == nil {
				s.device = current
			}
		}
		s.status.NeedsSetup, s.status.State = s.device.NeedsSetup, "available"
	case "download":
		s.image, err = updater.Download(ctx, s.device, s.status.Latest, func(p firmware.Progress) {
			job.mu.Lock()
			job.status.Size, job.status.QueueAhead = p.Size, p.QueueAhead
			job.mu.Unlock()
		})
		if err == nil && (s.image.Version != s.status.Latest || s.image.Size <= 0) {
			err = errors.New("unexpected firmware image")
		}
		s.status.Size, s.status.State = s.image.Size, "ready"
	case "install":
		err = updater.Install(ctx, s.device, s.image)
	}
	if err != nil {
		s.discard(updater)
		s.status.State, s.status.Reason, s.status.Size = "failed", firmware.Message(err), 0
		diagnostics.Error(ctx, "system.firmware_"+action, "failed", diagnostics.Elapsed(start))
	} else if action != "install" {
		diagnostics.Info(ctx, "system.firmware_"+action, "success", diagnostics.Elapsed(start))
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	// sysupgrade 接手后直到系统停服都保持独占, 保留其即将写入的固件和备份.
	if s.status.State != "installing" {
		job.release()
	}
	s.status.Revision = firmwareRevision()
	job.firmwareState = s
	job.cancel()
	close(job.done)
	job.done = nil
}

func (job *firmwareTask) release() {
	if job.finish != nil {
		job.finish()
		job.finish = nil
	}
}

func (job *firmwareTask) stop(updater FirmwareUpdater) {
	job.mu.Lock()
	job.stopping = true
	done := job.done
	// 只取消网络检查和下载, 软件包操作和系统升级由各自的命令时限收尾.
	if done != nil && (job.status.State == "checking" || job.status.State == "downloading") {
		job.cancel()
	}
	job.mu.Unlock()
	if done != nil {
		<-done
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.status.State != "installing" {
		job.discard(updater)
	}
	job.release()
}
