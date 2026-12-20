package openwrt

import (
	"context"
	"math"
	"net"
	"path/filepath"
	"strings"
)

// 采样和 nlbwmon 提交之间仍会有新流量. 重置只核对目标设备两个方向的下限.
func verifyTrafficCheckpoint(ctx context.Context, dir, day, mac string, baseline Traffic) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	addr, err := net.ParseMAC(DeviceMAC(mac))
	if err != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.ContainsAny(dir, "\x00\r\n") {
		return errResponse
	}
	s, err := openTrafficSnapshot(dir, day)
	if err != nil {
		return err
	}
	defer s.close()
	var total Traffic
	err = readTrafficFile(s.file, s.name, s.date, func(current [6]byte, row Traffic) error {
		if current == [6]byte(addr) {
			if row.Upload > math.MaxUint64-total.Upload || row.Download > math.MaxUint64-total.Download {
				return errResponse
			}
			total.Upload += row.Upload
			total.Download += row.Download
		}
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	if total.Upload < baseline.Upload || total.Download < baseline.Download {
		return errResponse
	}
	return s.syncCheckpoint(ctx)
}

func (s *trafficSnapshot) syncCheckpoint(ctx context.Context) error {
	// 先同步读取到的文件, 再同步目录中的文件名. 最后确认路径依然指向同一份数据.
	if err := s.file.Sync(); err != nil {
		return err
	}
	handle, err := s.root.Open(".")
	if err != nil {
		return err
	}
	defer handle.Close()
	if err := handle.Sync(); err != nil {
		return err
	}
	return s.unchanged(ctx)
}
