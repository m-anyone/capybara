package openwrt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"capybara/internal/atomicfile"
)

func UninstallService(ctx context.Context, script string) error {
	i, err := systemInstaller()
	if err != nil {
		return err
	}
	return i.uninstall(ctx, script)
}

// 用原入口本身记录待卸载操作. 断电后开机链接已失效, 重新安装时可原样恢复.
func (f serviceFile) pendingEntry() string {
	return filepath.Join(filepath.Dir(f.entry), ".capybara-uninstall.pending")
}

func (f serviceFile) moveEntry(from, to string) error {
	if err := atomicfile.RenameNew(from, to); err != nil {
		return err
	}
	return syncConfigDir(filepath.Dir(f.entry))
}

func (f serviceFile) restoreEntry() error {
	pending := f.pendingEntry()
	if _, err := os.Lstat(pending); os.IsNotExist(err) {
		return nil
	}
	staged := f
	staged.entry = pending
	if err := staged.inspect(); err != nil {
		return err
	}
	return f.moveEntry(pending, f.entry)
}

func (i serviceInstaller) uninstall(ctx context.Context, script string) error {
	unlock, err := i.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := i.directories(false); err != nil {
		return err
	}
	if _, err := i.bootLinks(); err != nil {
		return err
	}
	f := i.script(script)
	entry, pending := f.entry, f.pendingEntry()
	_, err = os.Lstat(entry)
	active := err == nil
	if !active {
		if !os.IsNotExist(err) {
			return err
		}
		f.entry = pending
	}
	if err := f.inspect(); err != nil {
		return err
	}
	if active {
		if err := f.moveEntry(entry, pending); err != nil {
			return err
		}
		f.entry = pending
		if f.legacy != nil {
			f.legacy.path = pending
		}
	}
	if err := i.stop(ctx); err != nil {
		if active {
			if checkErr := f.checkRemoval(entry); checkErr != nil {
				return errors.Join(err, checkErr)
			}
			return errors.Join(err, f.moveEntry(pending, entry))
		}
		return err
	}
	if err := f.checkRemoval(entry); err != nil {
		return err
	}
	// rc.common disable 会匹配所有同名优先级, 这里逐项核对并移除安装器维护的两个链接.
	dir := filepath.Join(i.root, "/etc/rc.d")
	for _, name := range bootNames {
		if _, err := i.bootLinks(); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := syncConfigDir(dir); err != nil {
		return err
	}
	if count, err := i.bootLinks(); err != nil || count != 0 {
		return errors.New("请核对卸载期间变化的开机和关机链接")
	}
	if err := f.checkRemoval(entry); err != nil {
		return err
	}
	if f.installed != nil {
		if err := os.Remove(f.path); err != nil {
			return err
		}
		if err := syncConfigDir(filepath.Dir(f.path)); err != nil {
			return err
		}
	}
	if f.legacy != nil || f.linked() {
		if err := os.Remove(pending); err != nil {
			return err
		}
	}
	return syncConfigDir(filepath.Dir(entry))
}

// 停止服务可能耗时. 再次核对管理员改动并保留冲突文件.
func (f serviceFile) checkRemoval(entry string) error {
	if _, err := os.Lstat(entry); !os.IsNotExist(err) {
		return fmt.Errorf("请核对卸载期间新增的服务入口 %s", entry)
	}
	if f.legacy != nil {
		return f.legacy.verify()
	}
	if _, err := os.Lstat(f.entry); !os.IsNotExist(err) && !f.linked() {
		return fmt.Errorf("请核对卸载记录 %s", f.entry)
	}
	if f.installed != nil {
		return f.verify()
	}
	return nil
}
