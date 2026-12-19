package backup

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"capybara/internal/openwrt"
)

func validName(name string) bool {
	path := "/" + name
	return (strings.HasPrefix(name, "etc/") || path == openwrt.LimitKeepPath || path == openwrt.AccessKeepPath) && fs.ValidPath(name) &&
		!strings.ContainsRune(name, '\\') && strings.IndexFunc(name, unicode.IsControl) < 0
}

// 即使目标机的 sysupgrade 清单已有这些文件, 也要收紧权限并核验内容.
func managedAsset(path string) bool {
	return path == openwrt.LimitKeepPath || path == openwrt.LimitHookPath || slices.Contains(openwrt.AccessAssetPaths, path)
}

// 新版 sysupgrade 会额外生成服务开关脚本. 只迁移系统清单内的配置,
// 排除卡皮巴拉本机数据库, 会话及临时文件.
func excluded(name string) bool {
	return name == "etc/uci-defaults/10_disable_services" || name == "etc/capybara" ||
		strings.HasPrefix(name, "etc/capybara/") || strings.HasPrefix(name, "etc/capybara.db")
}

// 逐级 Lstat, 防止通过已有链接写到清单外. 导入只会保留或收紧现有权限.
func targetMode(root, name string, mode int64) (int64, error) {
	if "/"+name == openwrt.RootCrontabPath || managedAsset("/"+name) ||
		name == "etc/shadow" || name == "etc/gshadow" || strings.HasPrefix(name, "etc/dropbear/") || strings.HasSuffix(name, ".key") {
		mode &= 0600
	}
	parts := strings.Split(name, "/")
	for i, part := range parts {
		root = filepath.Join(root, part)
		info, err := os.Lstat(root)
		if os.IsNotExist(err) {
			break
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return 0, ErrInvalid
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return 0, ErrInvalid
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
			return 0, ErrInvalid
		}
		mode &= int64(info.Mode().Perm())
	}
	if mode&0400 == 0 {
		return 0, ErrInvalid
	}
	return mode, nil
}
