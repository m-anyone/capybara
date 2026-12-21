package openwrt

import (
	"context"
	"errors"
	"os"
	"testing"
)

// 模拟提交后中断, 服务重新启动后又在重载完成时丢失回执.
func TestDeviceHostnameRecovery(t *testing.T) {
	f := testDeviceName(t)
	ctx := t.Context()
	f.onWrite = func() error {
		f.readFail = true
		return context.DeadlineExceeded
	}
	if _, err := f.save(ctx, "Jupiter"); !errors.Is(err, ErrDeviceHostnameRecovery) || f.disk.Hostname != "Jupiter" || f.live.Hostname != "" {
		t.Fatal(f.disk, f.live, err)
	}
	// 用新客户端接手同一份记录, 暂存修改和已停用的服务均保留原状.
	c := testClient(t)
	c.deviceNamePath, c.run = f.c.deviceNamePath, f.c.run
	f.readFail, f.pending = false, true
	if err := c.RecoverDeviceHostname(ctx); !errors.Is(err, ErrDeviceHostnameBlocked) {
		t.Fatal(err)
	}
	f.pending, f.stopped = false, true
	if err := c.RecoverDeviceHostname(ctx); !errors.Is(err, ErrDeviceHostnameRecovery) || f.reloads != 0 {
		t.Fatal(err)
	}
	f.stopped = false
	f.onReload = func() error {
		f.readFail = true
		return nil
	}
	if err := c.RecoverDeviceHostname(ctx); !errors.Is(err, ErrDeviceHostnameRecovery) || f.disk != f.live {
		t.Fatal(f.disk, f.live, err)
	}
	f.readFail, f.onReload = false, nil
	// 弹窗读到的已提交值与目标相同, 保存仍然要先完成恢复.
	if _, err := c.SetDeviceHostname(ctx, laptopMAC, f.disk.state(laptopMAC).Revision, "Jupiter"); err != nil {
		t.Fatal(err)
	}
	if err := c.RecoverDeviceHostname(ctx); err != nil || f.reloads != 2 || f.writes != 1 {
		t.Fatal(f.reloads, f.writes, err)
	}
	f.clean(t)
}

func TestDeviceHostnameRollbackRecovery(t *testing.T) {
	f := testDeviceName(t)
	f.stopped = true
	if _, err := f.save(t.Context(), "Mac"); !errors.Is(err, errUnavailable) || f.writes != 0 {
		t.Fatal(err)
	}
	f.stopped = false
	f.onReload = func() error { return errUnavailable }
	if _, err := f.save(t.Context(), "Mac"); !errors.Is(err, ErrDeviceHostnameRecovery) || f.disk.Kind != "absent" {
		t.Fatal(f.disk, err)
	}
	f.onReload = nil
	if err := f.c.RecoverDeviceHostname(t.Context()); err != nil || f.disk != f.live || f.reloads != 3 || f.writes != 2 {
		t.Fatal(f.disk, f.live, err)
	}
	f.clean(t)
}

func TestDeviceHostnameJournal(t *testing.T) {
	for _, mode := range []string{"external", "cleanup", "malformed", "before"} {
		t.Run(mode, func(t *testing.T) {
			f := testDeviceName(t)
			change := deviceChange[deviceNameRecord]{laptopMAC, f.disk, f.disk.withName("Mac")}
			if err := f.c.deviceNames().begin(change); err != nil {
				t.Fatal(err)
			}
			path := f.c.deviceNamePath
			want := 0
			switch mode {
			case "malformed":
				if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := f.save(t.Context(), "Mac"); !errors.Is(err, ErrDeviceHostnameBlocked) || f.writes != 0 || f.reloads != 0 {
					t.Fatal(err)
				}
				return
			case "external":
				f.disk = f.disk.withName("Admin")
			case "cleanup":
				if err := os.Rename(path, path+".done"); err != nil {
					t.Fatal(err)
				}
			case "before":
				want = 1
			}
			before := f.disk
			for range 2 {
				if err := f.c.RecoverDeviceHostname(t.Context()); err != nil || f.writes != 0 || f.reloads != want || f.disk != before {
					t.Fatal(f.disk, f.reloads, err)
				}
			}
			f.clean(t)
		})
	}
}
