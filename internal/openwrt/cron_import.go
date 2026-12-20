package openwrt

import (
	"errors"
	"os"
	"path/filepath"
)

// 该标记只供 OpenWrt cron 识别尚未确认的时区或重启计划. 具体恢复进度以导入事务为准.
const importRebootMarker = "/etc/capybara-reboot.pending"

func PauseImportReboot(pause bool) error {
	return pauseImportReboot(importRebootMarker, pause)
}

func pauseImportReboot(path string, pause bool) error {
	f, err := openConfigFile(path, true)
	if errors.Is(err, os.ErrNotExist) {
		if !pause {
			return nil
		}
		f, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	}
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil || info.Size() != 0 {
		f.Close()
		return ErrCronConflict
	}
	if pause {
		// 先同步标记和目录再提交 UCI 或 cron. 断电后 cron 可以独立判断本次是否应跳过.
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	} else {
		if err := f.Close(); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return syncConfigDir(filepath.Dir(path))
}
