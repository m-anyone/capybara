package openwrt

import (
	"errors"
	"os/exec"
	"slices"
	"testing"
)

func TestDeviceLimitStaleEdits(t *testing.T) {
	s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}}
	c := s.client(t)
	if _, err := exec.LookPath("ucode"); err == nil {
		// 在 OpenWrt 上用隔离的 UCI 配置和真实规则生成器回放两端的请求.
		c, _ = powerLimitClient(t, "", "")
	}
	ctx := t.Context()
	save := func(before, after DeviceLimit) {
		t.Helper()
		if err := c.SetDeviceLimit(ctx, before, after); err != nil {
			t.Fatalf("save %+v: %v", after, err)
		}
	}
	conflict := func(before, after DeviceLimit) {
		t.Helper()
		// 冲突只允许读取 UCI, 规则生成, 防火墙注册和内核应用都应留给重新确认后的操作.
		run := c.run
		defer func() { c.run = run }()
		c.run = func(cmd *exec.Cmd) error {
			if cmd.Path != "/usr/bin/ucode" || len(cmd.Args) != 3 || cmd.Args[2] != limitsReadCode {
				t.Fatal("unexpected command for stale limit")
			}
			return run(cmd)
		}
		if err := c.SetDeviceLimit(ctx, before, after); !errors.Is(err, ErrLimitChanged) {
			t.Fatalf("stale change %+v -> %+v: %v", before, after, err)
		}
	}
	check := func(want ...DeviceLimit) {
		t.Helper()
		got, err := c.DeviceLimits(ctx)
		if err != nil || !got.Active || !slices.Equal(got.Limits, want) {
			t.Fatalf("got %+v, want %+v, err=%v", got, want, err)
		}
	}

	empty := DeviceLimit{MAC: limitedMAC}
	initial := DeviceLimit{MAC: limitedMAC, Download: 20000, Upload: 5000}
	reduced := DeviceLimit{MAC: limitedMAC, Download: 2000, Upload: 5000}
	updated := DeviceLimit{MAC: limitedMAC, Download: 2000, Upload: 1000}
	other := DeviceLimit{MAC: "02:00:00:00:00:02", Download: 7000}
	save(empty, initial)
	conflict(empty, reduced)
	save(initial, reduced)
	// 手机改了下载, 电脑旧弹窗只改上传. 重新加载后允许保留手机的修改.
	conflict(initial, DeviceLimit{MAC: limitedMAC, Download: 20000, Upload: 1000})
	check(reduced)
	save(DeviceLimit{MAC: other.MAC}, other)
	save(reduced, updated)
	conflict(reduced, empty)
	check(updated, other)
	save(updated, empty)
	conflict(updated, initial)
	check(other)
}

// 两个页面同时首次设置限速时, 等待写锁的一方必须重新核对刚刚生效的配置.
func TestDeviceLimitConcurrentEdits(t *testing.T) {
	s := mockLimitSystem{net: limitNetwork{Devices: []string{"br-lan"}}}
	c := s.client(t)
	results := make(chan error, 2)
	for _, rate := range []int{1000, 2000} {
		go func() {
			results <- c.SetDeviceLimit(t.Context(), DeviceLimit{MAC: limitedMAC}, DeviceLimit{MAC: limitedMAC, Upload: rate})
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrLimitChanged) || s.writes != 1 || s.apply != 1 {
		t.Fatalf("results %v, %v, writes=%d, applied=%d", first, second, s.writes, s.apply)
	}
}
