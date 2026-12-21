package proxy

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

var (
	errStartup  = errors.New("代理服务启动失败, 请检查内核, 监听端口和配置")
	errFirewall = errors.New("透明代理网络未就绪, 请检查防火墙, 路由和依赖")
	errPackages = errors.New("安装透明代理组件失败, 请检查软件源, 存储空间和内核版本")
)

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func platformCheck(c Config, installed bool) error {
	if err := platformAssetState(platformAssets(), installed); err != nil {
		return err
	}
	matches, err := platformLinks(c.Enabled)
	if err != nil {
		return err
	}
	if !matches {
		return errors.New("代理开机启动配置已变化, 请修复服务")
	}
	if c.Enabled {
		if !exists(runDir+"/active") || !exists(runDir+"/applied") {
			return errFirewall
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := firewallInclude(ctx, "check"); err != nil {
			return err
		}
	}
	return nil
}

func runService(ctx context.Context, action string) error {
	if exec.CommandContext(ctx, initScript, action).Run() != nil {
		return errStartup
	}
	return nil
}

func platformApply(ctx context.Context, c Config, installed bool) error {
	files := platformAssets()
	for _, f := range files {
		if _, err := f.inspect(); err != nil {
			return err
		}
	}
	linksMatch, err := platformLinks(c.Enabled)
	if err != nil {
		return err
	}
	if installed {
		if err := syncPlatformAssets(files, true); err != nil {
			return err
		}
	}
	if !c.Enabled {
		if exists(initScript) {
			if !linksMatch {
				if err := runService(ctx, "disable"); err != nil {
					return err
				}
			}
			if err := runService(ctx, "stop"); err != nil {
				return err
			}
		}
		if exists(runDir) && exists(networkScript) {
			if exec.CommandContext(ctx, "/usr/bin/ucode", networkScript, "stop").Run() != nil {
				return errFirewall
			}
		}
		if err := firewallInclude(ctx, "off"); err != nil {
			return err
		}
		if !installed {
			if err := syncPlatformAssets(files, false); err != nil {
				return err
			}
		}
		return platformCheck(c, installed)
	}
	if err := firewallInclude(ctx, "on"); err != nil {
		return err
	}
	if err := firewallInclude(ctx, "check"); err != nil {
		return err
	}
	if !linksMatch {
		if err := runService(ctx, "enable"); err != nil {
			return err
		}
	}
	if sameCore() && exists(runDir+"/active") && coreReady(ctx, c) {
		if err := runService(ctx, "reload"); err != nil {
			return err
		}
	} else {
		if err := runService(ctx, "stop"); err != nil {
			return err
		}
		if err := waitForPorts(ctx); err != nil {
			return err
		}
		if err := runService(ctx, "start"); err != nil {
			return err
		}
	}
	// procd 接收请求后异步拉起核心. 等到本机控制器版本与目标一致, 由上层事务再次回读.
	for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline); {
		if sameCore() && coreReady(ctx, c) {
			return platformCheck(c, installed)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return errStartup
}

// procd 先确认停止请求, 旧实例可能仍在关闭连接.
func waitForPorts(ctx context.Context) error {
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := checkPorts(ctx)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// 校验执行文件 inode 来区分正在运行的旧版本和外部安装的 Mihomo.
func sameCore() bool {
	wanted, err := os.Stat(Root + "/mihomo")
	if err != nil {
		return false
	}
	paths, _ := filepath.Glob("/proc/[0-9]*/exe")
	for _, path := range paths {
		if running, err := os.Stat(path); err == nil && os.SameFile(wanted, running) {
			return true
		}
	}
	return false
}
