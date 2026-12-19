package openwrt

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

type accessChanges struct {
	root          string
	files         map[string]string
	added         []string
	previousInput string
}

func (a accessChanges) read(name string) (string, error) {
	path := filepath.Join(a.root, name)
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0022 != 0 || fi.Size() > 128<<10 ||
		fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || fi.Sys().(*syscall.Stat_t).Nlink != 1 {
		return "", ErrManagementAccess
	}
	buf, err := os.ReadFile(path)
	if err != nil || !ValidAccessAsset(name, buf) {
		return "", ErrManagementAccess
	}
	return string(buf), nil
}

// 用户更换监听端口时, 只替换格式完整且仍是旧版本的端口文件.
func (a accessChanges) replaceInput(old, next string) error {
	dir := filepath.Join(a.root, "/etc")
	f, err := os.CreateTemp(dir, ".capybara-access-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(next); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil {
		return err
	} else if closeErr != nil {
		return closeErr
	}
	if current, err := a.read(accessInputPath); err != nil || current != old {
		return ErrManagementAccess
	}
	return os.Rename(f.Name(), filepath.Join(a.root, accessInputPath))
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
			if name != accessInputPath {
				return ErrManagementAccess
			}
			if err := a.replaceInput(old, data); err != nil {
				return err
			}
			a.previousInput = old
		}
	}
	return nil
}

func (a accessChanges) undo() {
	if a.previousInput != "" {
		_ = a.replaceInput(a.files[accessInputPath], a.previousInput)
	}
	for _, name := range a.added {
		if current, err := a.read(name); err == nil && current == a.files[name] {
			_ = os.Remove(filepath.Join(a.root, name))
		}
	}
}
