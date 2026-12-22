package proxy

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"capybara/internal/openwrt"
)

type Manager struct {
	mu        sync.Mutex
	verified  verifiedBinary
	root      string
	apply     func(context.Context, Config, bool) error
	ready     func(context.Context, Config) bool
	check     func(Config, bool) error
	preflight func(context.Context, Config) error
}

func New() *Manager {
	return &Manager{root: Root, apply: platformApply, ready: coreReady, check: platformCheck, preflight: platformPreflight}
}

// 设备配置只读取本地版本. 运行情况由列表在持有设备历史锁的操作结束后单独核验.
func (m *Manager) Devices() ([]Device, error) {
	c, _, err := m.load()
	// 列表仍可展示现有设备. 跨服务清理须等到服务确认完成, 避免把中间状态当作已删除.
	if err == nil && m.Pending() {
		return c.Devices, ErrBusy
	}
	return c.Devices, err
}

// 列表只探测本机控制器版本. 订阅, 规则和节点详情由代理面板按需加载.
func (m *Manager) DeviceProxyRunning(ctx context.Context) (bool, error) {
	c, _, err := m.load()
	if err != nil {
		return false, err
	}
	if m.Pending() {
		return false, ErrBusy
	}
	running := c.Enabled && m.ready(ctx, c)
	return running, ctx.Err()
}

func (m *Manager) State(ctx context.Context) (State, error) {
	c, _, err := m.load()
	if err != nil {
		return State{}, err
	}
	svc := Service{Revision: c.serviceRevision(), Installed: c.Version != "", Enabled: c.Enabled, Version: c.Version, Recommended: recommended, DownloadURL: downloadURL, Size: UploadSize, Rollback: c.Previous != ""}
	s := State{Service: svc, Task: Task{State: "idle"}, Subscriptions: slices.Clone(c.Subscriptions), Groups: slices.Clone(c.Groups), Devices: slices.Clone(c.Devices), Rules: c.Rules}
	if s.Subscriptions == nil {
		s.Subscriptions = []Subscription{}
	}
	if s.Groups == nil {
		s.Groups = []Group{}
	}
	if s.Devices == nil {
		s.Devices = []Device{}
	}
	s.Rules.Revision = openwrt.Revision(c.Rules)
	if s.Rules.Direct == nil {
		s.Rules.Direct = []string{}
	}
	if s.Rules.Proxy == nil {
		s.Rules.Proxy = []string{}
	}
	for i, sub := range c.Subscriptions {
		s.Subscriptions[i].URL = ""
		s.Subscriptions[i].Revision = openwrt.Revision(sub)
		s.Subscriptions[i].Nodes = []Node{}
	}
	for i, g := range c.Groups {
		s.Groups[i].Revision = openwrt.Revision(g)
	}
	for i, d := range c.Devices {
		s.Devices[i].Revision = openwrt.Revision(d)
	}
	if c.Enabled {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		readCore(ctx, c, &s)
	}
	if svc.Installed {
		if _, err := m.snapshot(c, nil); err != nil {
			s.Service.Reason = err.Error()
		} else if _, err := os.Lstat(m.path("mihomo")); err != nil {
			s.Service.Reason = "内核文件缺失, 请重新安装"
		} else if err := m.check(c, true); err != nil {
			s.Service.Reason = err.Error()
		} else if c.Enabled && !s.Service.Running {
			s.Service.Reason = "代理服务未运行, 请检查配置后重试"
		}
	}
	if m.Pending() {
		// 正常应用也持有恢复记录. 只有写入已经结束且记录仍在时才显示待恢复提示.
		if m.mu.TryLock() {
			if m.Pending() {
				s.Service.Reason = "代理变更待恢复, 可在设置页查看进度"
			}
			m.mu.Unlock()
		} else {
			s.Service.Reason = ""
		}
	}
	return s, nil
}

func (m *Manager) Pending() bool {
	_, err := os.Lstat(m.path(journalFile))
	return !os.IsNotExist(err)
}

func (m *Manager) Recover(ctx context.Context) error {
	if !m.mu.TryLock() {
		return ErrBusy
	}
	defer m.mu.Unlock()
	return m.recoverLocked(ctx)
}

// 启动耗时任务前先拒绝已过期的版本. Execute 会在恢复现场后持锁复查.
func (m *Manager) Check(q Command) error {
	if m.Pending() {
		return nil
	}
	c, _, err := m.load()
	if err != nil {
		return err
	}
	return c.check(q)
}

func (m *Manager) Execute(ctx context.Context, q Command, upload io.Reader, progress func(Progress)) error {
	if !m.mu.TryLock() {
		return ErrBusy
	}
	defer m.mu.Unlock()
	if err := m.recoverLocked(ctx); err != nil {
		return err
	}
	c, data, err := m.load()
	if err != nil {
		return err
	}
	if err := c.check(q); err != nil {
		return err
	}
	before, err := m.snapshot(c, data)
	if err != nil {
		return err
	}
	if c.Secret == "" {
		c.Secret = randomHex(32)
	}
	if (c.Version != "" || q.Action == "install" || q.Action == "upload") && q.Action != "refresh" && q.Action != "test" && q.Action != "refresh-rules" {
		if err := m.preflight(ctx, c); err != nil {
			return err
		}
	}
	if progress == nil {
		progress = func(Progress) {}
	}
	var prepare func(string) error
	switch q.Action {
	case "refresh", "test", "refresh-rules":
		return coreAction(ctx, c, q.Action, q.ID)
	case "start", "stop", "repair", "rollback", "uninstall", "install", "upload":
		if q.Action == "install" || q.Action == "upload" {
			if err := m.checkInstallPaths(c); err != nil {
				return err
			}
		}
		if err := changeService(&c, q.Action); err != nil {
			return err
		}
		if q.Action == "start" || q.Action == "repair" || q.Action == "install" || q.Action == "upload" {
			prepare = func(tmp string) error {
				if q.Action == "install" || q.Action == "upload" {
					if q.Action == "upload" && upload == nil {
						return ErrPackage
					}
					if err := m.stage(ctx, upload, progress, tmp); err != nil {
						return err
					}
				}
				progress(Progress{Message: "正在检查并安装代理组件"})
				return platformDeps(ctx)
			}
		}
	default:
		if err := c.edit(q); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.commit(ctx, before, c, prepare, progress)
}

func changeService(c *Config, action string) error {
	if action == "install" || action == "upload" {
		if c.Version != recommended {
			c.Previous = c.Version
		}
		c.Version = recommended
	} else if c.Version == "" {
		return ErrOffline
	}
	switch action {
	case "uninstall":
		c.Enabled, c.Version, c.Previous = false, "", ""
	case "stop":
		c.Enabled = false
	case "rollback":
		if c.Previous == "" {
			return errors.New("暂无可回滚版本")
		}
		c.Version, c.Previous = c.Previous, c.Version
	case "start", "repair", "install", "upload":
		c.Enabled = true
	}
	return nil
}
