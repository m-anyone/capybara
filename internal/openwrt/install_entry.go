package openwrt

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"capybara/internal/layout"
)

// 程序和服务脚本保留 OpenWrt 的入口名称. procd 从脚本链接目标的
// basename 推导服务名称, 所以实际脚本也叫 capybara.
type serviceFile struct {
	installAsset
	entry  string
	legacy *installAsset
}

func (i serviceInstaller) file(entry, target string, data io.ReaderAt, size int64) serviceFile {
	return serviceFile{
		installAsset: installAsset{path: filepath.Join(i.root, target), data: data, size: size},
		entry:        filepath.Join(i.root, entry),
	}
}

func (f serviceFile) linked() bool {
	return layout.TrustedLink(f.entry, f.path)
}

// 旧版普通文件须与安装来源一致. 入口与实际文件同时存在时保留现场.
func (f *serviceFile) inspect() error {
	info, err := os.Lstat(f.entry)
	switch {
	case errors.Is(err, os.ErrNotExist), err == nil && f.linked():
		return f.prepare()
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return fmt.Errorf("请核对安装入口 %s", f.entry)
	}
	old := f.installAsset
	old.path = f.entry
	if err := old.prepare(); err != nil {
		return err
	}
	if old.installed == nil {
		return fmt.Errorf("安装入口已变化, 请核对 %s", f.entry)
	}
	// 迁移前允许目标缺失, 或只留下等待交换的临时链接.
	if _, err := os.Lstat(f.path); !os.IsNotExist(err) && !layout.TrustedLink(f.path, f.path) {
		return fmt.Errorf("请核对已有文件 %s 和 %s", f.entry, f.path)
	}
	f.legacy = &old
	return nil
}

func (f *serviceFile) place() error {
	if f.legacy != nil {
		if err := layout.Migrate(f.entry, f.path, f.legacy.installed); err != nil {
			return err
		}
		f.installed = f.legacy.installed
		f.digest = f.legacy.digest
		f.legacy = nil
	} else {
		if err := f.publish(); err != nil {
			return err
		}
		if !f.linked() {
			if err := os.Symlink(f.path, f.entry); err != nil {
				return err
			}
		}
	}
	if err := syncConfigDir(filepath.Dir(f.entry)); err != nil {
		return err
	}
	return f.check()
}

func (f serviceFile) check() error {
	if !f.linked() {
		return fmt.Errorf("请核对 %s 的链接目标", f.entry)
	}
	return f.verify()
}

func (i serviceInstaller) directories(create bool) error {
	for _, name := range []string{"/usr", "/usr/bin", "/etc", "/etc/init.d", "/etc/rc.d"} {
		if !layout.TrustedDir(filepath.Join(i.root, name)) {
			return fmt.Errorf("请核对系统目录 %s 的属主和权限", name)
		}
	}
	for _, name := range []string{"/opt", layout.Dir, filepath.Dir(layout.Script)} {
		path := filepath.Join(i.root, name)
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			if !create {
				continue
			}
			if err := os.Mkdir(path, 0755); err != nil {
				return err
			}
			if err := syncConfigDir(filepath.Dir(path)); err != nil {
				return err
			}
		}
		if !layout.TrustedDir(path) {
			return fmt.Errorf("请核对安装目录 %s 的属主和权限", path)
		}
	}
	return nil
}
