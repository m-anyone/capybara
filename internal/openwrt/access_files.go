package openwrt

import (
	"errors"
	"os"
	"path/filepath"
)

type accessChanges struct {
	root     string
	files    map[string]string
	added    []string
	previous map[string]string
}

func (a accessChanges) read(name string) (string, error) {
	return a.readAsset(name, recoverAsset)
}

func (a accessChanges) readAsset(name string, mode managedRead) (string, error) {
	path := filepath.Join(a.root, name)
	buf, err := readManagedFile(path, mode, 128<<10, func(data []byte) bool {
		return ValidAccessAsset(name, data) || name == accessHookPath && legacyAccessDeny(data) != ""
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", ErrManagementAccess
	}
	return string(buf), err
}

// 升级和回滚都在原目录写入并同步临时文件, 发布前再次核对正式文件及待发布文件.
func (a accessChanges) replace(name, old, next string) error {
	path := filepath.Join(a.root, name)
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".capybara-access-*")
	if err != nil {
		return err
	}
	if _, err = f.WriteString(next); err == nil {
		err = f.Sync()
	}
	info, statErr := f.Stat()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if statErr != nil || info.Mode() != 0600 {
		return ErrManagementAccess
	}
	if err == nil {
		current, readErr := a.read(name)
		if readErr != nil || current != old {
			err = ErrManagementAccess
		}
	}
	if !sameManagedFile(f.Name(), info, 1) {
		return ErrManagementAccess
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	if err := syncConfigDir(dir); err != nil {
		return errors.Join(errManagedSync, err)
	}
	return nil
}

func (a *accessChanges) install() error {
	for _, name := range AccessAssetPaths {
		data := a.files[name]
		if !ValidAccessAsset(name, []byte(data)) {
			return ErrManagementAccess
		}
		// 先读, 让重复启动保持原文件和闪存写入次数.
		old, err := a.read(name)
		if errors.Is(err, os.ErrNotExist) {
			if err := installManagedFile(filepath.Join(a.root, name), data); err != nil {
				return err
			}
			a.added = append(a.added, name)
		} else if err != nil {
			return err
		} else if old != data {
			if name != accessInputPath && name != accessHookPath {
				return ErrManagementAccess
			}
			// 已完成替换但目录同步失败时, 仍可用原文回滚.
			err := a.replace(name, old, data)
			if err != nil && !errors.Is(err, errManagedSync) {
				return err
			}
			if a.previous == nil {
				a.previous = make(map[string]string)
			}
			a.previous[name] = old
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (a accessChanges) undo() {
	for name, old := range a.previous {
		_ = a.replace(name, a.files[name], old)
	}
	for _, name := range a.added {
		if current, err := a.read(name); err == nil && current == a.files[name] {
			_ = os.Remove(filepath.Join(a.root, name))
		}
	}
}
