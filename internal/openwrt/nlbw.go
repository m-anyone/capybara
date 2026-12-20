package openwrt

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

const (
	nlbwPath   = "/usr/sbin/nlbw"
	nlbwSocket = "/var/run/nlbwmon.sock"
)

var ErrNLBWMissing = errors.New("openwrt: nlbwmon is not installed")
var ErrNLBWMismatch = errors.New("openwrt: running nlbwmon differs from saved accounting configuration")
var ErrInvalidTrafficSample = errors.New("openwrt: invalid current traffic data")

type Traffic struct {
	Upload   uint64 `json:"upload"`
	Download uint64 `json:"download"`
}

// TrafficDay 按 MAC 汇总系统计数. 空日期读取 nlbwmon 内存中的当前周期.
func (c *Client) TrafficDay(ctx context.Context, day string) (map[string]Traffic, error) {
	out, err := c.trafficJSON(ctx, day)
	if err != nil {
		return nil, err
	}
	rows, err := parseNLBW(out)
	if day == "" && err != nil {
		return nil, ErrInvalidTrafficSample
	}
	return rows, err
}

// TrafficDevice 只保留选中设备的实时读数. 返回值区分缺失的设备和实际为零的计数.
func (c *Client) TrafficDevice(ctx context.Context, mac string) (Traffic, bool, error) {
	if mac = DeviceMAC(mac); mac == "" {
		return Traffic{}, false, errResponse
	}
	out, err := c.trafficJSON(ctx, "")
	if err != nil {
		return Traffic{}, false, err
	}
	row, present, err := parseNLBWDevice(out, mac)
	if err != nil {
		return Traffic{}, false, ErrInvalidTrafficSample
	}
	return row, present, nil
}

// -t 使用 YYYY-MM-DD, 客户端会将它转换成守护进程使用的数字日期.
func (c *Client) trafficJSON(ctx context.Context, day string) ([]byte, error) {
	args := []string{"-c", "json", "-g", "mac", "-o", "mac"}
	if day != "" {
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			return nil, errResponse
		}
		args = append(args, "-t", day)
	}
	out, err := c.readNLBW(ctx, args...)
	if day == "" && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrNLBWStopped
	}
	// 服务异常退出后可能残留套接字. 实时查询失败时再次确认服务状态.
	if day == "" && errors.Is(err, errUnavailable) {
		check, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var exit *exec.ExitError
		if errors.As(c.run(exec.CommandContext(check, nlbwService, "running")), &exit) && exit.ExitCode() == 1 {
			return nil, ErrNLBWStopped
		}
	}
	if err != nil {
		return nil, err
	}
	// 命令执行期间服务可能切换. 即便旧进程返回成功, 也要在发布读数前核对运行配置.
	if _, err := c.activeNLBW(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// 只通过固定程序和参数读取系统数据. 与其他状态查询共用输出大小限制.
func (c *Client) readNLBW(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var out statusBuffer
	cmd := exec.CommandContext(ctx, nlbwPath, args...)
	cmd.Stdout = &out
	if err := c.run(cmd); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		if errors.Is(err, errResponse) {
			return nil, errResponse
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNLBWMissing
		}
		return nil, errUnavailable
	}
	return out, nil
}
