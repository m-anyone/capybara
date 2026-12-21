package update

import (
	"os"
	"path/filepath"

	"capybara/internal/layout"
)

func installedPath() string {
	return installationPath(layout.Bin, layout.Program)
}

func runningInstallation(root string) string {
	path := installationPath(filepath.Join(root, layout.Bin), filepath.Join(root, layout.Program))
	if path == "" || !runningAt(root, path) {
		return ""
	}
	return path
}

// HasStaged 供服务在独占配置变更期间判断是否应暂缓迁移, 保留下载和登记文件的原路径.
func (p *Program) HasStaged() bool { return p.staged != "" }

// RefreshInstallation 在迁移或中断重试后重新定位程序与数据库, 供下一次在线更新使用.
func (p *Program) RefreshInstallation(database string) error {
	return p.refreshInstallation("/", database)
}

func (p *Program) refreshInstallation(root, database string) error {
	p.installMu.Lock()
	defer p.installMu.Unlock()
	path := runningInstallation(root)
	moved := p.path == filepath.Join(root, layout.Bin) && path == filepath.Join(root, layout.Program)
	if p.HasStaged() || path == "" || path != p.path && !moved {
		return errInstall
	}
	// 两个目录可以分步迁移. 数据库变更只接受原文件随整个私有目录移动.
	if database != p.database {
		dir, err := layout.DataDir(root)
		if err != nil || filepath.Dir(p.database) != filepath.Join(root, layout.DataLink) ||
			dir != filepath.Join(root, layout.Data) || database != filepath.Join(dir, filepath.Base(p.database)) {
			return errInstall
		}
	}
	p.path, p.database = path, database
	return nil
}

// 旧版直接更新入口文件. 新版只接受安装器创建的固定链接, 候选文件,
// 原子替换和中断恢复都使用实际程序所在的目录.
func installationPath(entry, program string) string {
	info, err := os.Lstat(entry)
	if err != nil {
		return ""
	}
	if info.Mode()&os.ModeSymlink != 0 {
		dir := filepath.Dir(program)
		if !layout.TrustedLink(entry, program) ||
			!layout.TrustedDir(filepath.Dir(entry)) || !layout.TrustedDir(filepath.Dir(dir)) || !layout.TrustedDir(dir) {
			return ""
		}
		entry = program
		info, err = os.Lstat(entry)
	}
	if err != nil || !owned(info) || info.Mode().Perm()&0022 != 0 {
		return ""
	}
	return entry
}
