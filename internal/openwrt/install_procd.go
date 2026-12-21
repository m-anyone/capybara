package openwrt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"capybara/internal/layout"
)

const serviceFilter = `{"name":"capybara"}`

var errRegistrationConflict = errors.New("请核对 procd 中的同名 capybara 服务")

// running 为 false 的实例也可能在等待 procd 重启. 只停止受管脚本注册的命令.
func (i serviceInstaller) registration(ctx context.Context) (bool, int, error) {
	var out statusBuffer
	cmd := exec.CommandContext(ctx, "/bin/ubus", "call", "service", "list", serviceFilter)
	cmd.Stdout = &out
	if err := i.run(cmd); err != nil {
		return false, 0, fmt.Errorf("查询 procd 服务: %w", err)
	}
	var services map[string]struct {
		Instances map[string]struct {
			Command []string
			PID     int
		}
	}
	if err := json.Unmarshal(out, &services); err != nil || services == nil {
		return false, 0, errResponse
	}
	if len(services) == 0 {
		return false, 0, nil
	}
	instances := services["capybara"].Instances
	if len(services) == 1 && len(instances) == 1 {
		for _, instance := range instances {
			if len(instance.Command) == 1 && instance.Command[0] == layout.Bin {
				return true, instance.PID, nil
			}
		}
	}
	return false, 0, errRegistrationConflict
}

func (i serviceInstaller) stop(ctx context.Context) error {
	// 与脚本的 term_timeout 190 对齐, 给正在执行的系统任务留出收尾时间.
	ctx, cancel := context.WithTimeout(ctx, 195*time.Second)
	defer cancel()
	registered, pid, err := i.registration(ctx)
	if err != nil || !registered {
		return err
	}
	// 使用与 rc.common stop 相同的 procd 操作, 支持脚本已移走后的重试.
	cmd := exec.CommandContext(ctx, "/bin/ubus", "call", "service", "delete", serviceFilter)
	if err := i.run(cmd); err != nil {
		return fmt.Errorf("停止卡皮巴拉服务: %w", err)
	}
	for {
		present, _, err := i.registration(ctx)
		if err != nil {
			return err
		}
		if !present {
			_, err := os.Stat(filepath.Join(i.root, "proc", strconv.Itoa(pid)))
			if pid == 0 || os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("等待服务退出: %w", ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}
