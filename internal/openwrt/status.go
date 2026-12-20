package openwrt

import (
	"context"
	"encoding/json"
)

// System 的运行时间以秒为单位, CPU 使用率为百分比, 内存和硬盘容量以字节为单位.
type System struct {
	Hostname        string     `json:"hostname"`
	Model           string     `json:"model"`
	Version         string     `json:"version"`
	Uptime          uint64     `json:"uptime"`
	MemoryTotal     uint64     `json:"memoryTotal"`
	MemoryFree      uint64     `json:"memoryFree"`
	Kernel          string     `json:"kernel"`
	Target          string     `json:"target"`
	CPUUsage        *float64   `json:"cpuUsage,omitempty"`
	CPUCores        int        `json:"cpuCores,omitempty"`
	MemoryAvailable uint64     `json:"memoryAvailable"`
	Disk            *DiskUsage `json:"disk,omitempty"`
	LAN             Interface  `json:"lan"`
	WAN             Interface  `json:"wan"`
}

// Status 由服务端在会话授权后调用. 一次启动 ucode 读取系统与网络状态.
func (c *Client) Status(ctx context.Context) (System, error) {
	var data statusBuffer
	if err := c.readStatus(ctx, &data); err != nil {
		return System{}, err
	}
	var result struct {
		Board struct {
			Hostname string          `json:"hostname"`
			Model    string          `json:"model"`
			Kernel   json.RawMessage `json:"kernel"`
			Release  struct {
				Target  json.RawMessage `json:"target"`
				Version string          `json:"version"`
			} `json:"release"`
		} `json:"board"`
		Info struct {
			Root   json.RawMessage `json:"root"`
			Uptime *uint64         `json:"uptime"`
			Memory struct {
				Available json.RawMessage `json:"available"`
				Total     uint64          `json:"total"`
				Free      *uint64         `json:"free"`
			} `json:"memory"`
		} `json:"info"`
		LAN json.RawMessage `json:"lan"`
		WAN json.RawMessage `json:"wan"`
	}
	if json.Unmarshal(data, &result) != nil {
		return System{}, errResponse
	}
	board, info := result.Board, result.Info
	if board.Hostname == "" || board.Release.Version == "" || info.Uptime == nil || info.Memory.Total == 0 || info.Memory.Free == nil || *info.Memory.Free > info.Memory.Total {
		return System{}, errResponse
	}
	available := *info.Memory.Free
	if value := optional[*uint64](info.Memory.Available); value != nil && *value <= info.Memory.Total {
		available = *value
	}
	cpu := c.cpu.usage(ctx)
	if err := ctx.Err(); err != nil {
		return System{}, err
	}
	return System{
		Kernel: optional[string](board.Kernel), Target: optional[string](board.Release.Target),
		CPUUsage: cpu.percent, CPUCores: cpu.cores,
		MemoryAvailable: available, Disk: readDiskUsage(info.Root),
		LAN: readInterface(result.LAN), WAN: readInterface(result.WAN),
		Hostname: board.Hostname, Model: board.Model, Version: board.Release.Version,
		Uptime: *info.Uptime, MemoryTotal: info.Memory.Total, MemoryFree: *info.Memory.Free,
	}, nil
}
