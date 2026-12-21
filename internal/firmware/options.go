package firmware

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

// 保留用户在命令行使用的构建选项. 需要更换设备, 分区或软件包的升级交由用户另行确认.
func (c *Client) customBuild(options map[string]json.RawMessage) bool {
	for _, key := range []string{
		"device", "command", "force", "init_script", "pre_install", "clean_slate",
		"remove", "add", "fstype", "image_type", "rev_code", "rootfs_size",
		"ignored_defaults", "ignored_changes", "repository_aliases",
	} {
		if _, ok := options[key]; ok {
			return true
		}
	}
	switch string(options["repositories_mode"]) {
	case `"disable"`:
		return false
	case "", `"append"`:
		return c.extraFeeds()
	default:
		return true
	}
}

// owut 默认会把额外 APK 源的地址和签名公钥提交给构建服务.
// 仅允许系统默认软件源, 源文件和地址始终留在本机.
func (c *Client) extraFeeds() bool {
	dir := filepath.Join(c.root, "/etc/apk/repositories.d")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !os.IsNotExist(err)
	}
	for _, entry := range entries {
		if entry.Name() == "distfeeds.list" || entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 128<<10 {
			return true
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return true
		}
		for line := range bytes.Lines(data) {
			if bytes.HasPrefix(bytes.TrimSpace(line), []byte("http")) {
				return true
			}
		}
	}
	return false
}
