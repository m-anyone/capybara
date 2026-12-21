package firmware

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// sysupgrade 校验平台适配性, 构建清单另行确认目标版本和实际下载的摘要.
func (image *Image) verifyDownload() error {
	if err := image.measure(); err != nil {
		return err
	}
	var manifest struct {
		Version   string   `json:"version_number"`
		Profile   string   `json:"id"`
		Supported []string `json:"supported_devices"`
		Target    string   `json:"target"`
		Images    []struct {
			SHA256, Filesystem, Type string
		} `json:"images"`
	}
	path := strings.TrimSuffix(image.path, ".bin") + "-manifest.json"
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errVerify
	}
	defer file.Close()
	const maxManifest = 2 << 20
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxManifest ||
		json.NewDecoder(io.LimitReader(file, maxManifest)).Decode(&manifest) != nil ||
		manifest.Version != image.Version || manifest.Target != image.device.target ||
		!image.device.matchesProfile(manifest.Profile, manifest.Supported) {
		return errVerify
	}
	for _, item := range manifest.Images {
		if item.SHA256 == hex.EncodeToString(image.digest[:]) && item.Filesystem == image.device.rootfs && image.device.matchesType(item.Type) {
			return nil
		}
	}
	return errVerify
}

func (image *Image) measure() error {
	if !privateDir(filepath.Dir(image.path)) {
		return errVerify
	}
	f, err := os.OpenFile(image.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errVerify
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Mode().Perm()&0022 != 0 {
		return errVerify
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) {
		return errVerify
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n != info.Size() {
		return errVerify
	}
	image.Size = n
	copy(image.digest[:], h.Sum(nil))
	return nil
}

// owut 用下划线替换设备名中的逗号, 同一固件还可能支持多个设备别名.
func (d Device) matchesProfile(profile string, supported []string) bool {
	if strings.HasPrefix(d.target, "armsr/") {
		return profile == "generic"
	}
	board := strings.ReplaceAll(d.board, ",", "_")
	if board == profile {
		return true
	}
	for _, alias := range supported {
		if board == strings.ReplaceAll(alias, ",", "_") {
			return true
		}
	}
	return false
}

// 同一清单可能还包含单独的内核, 根文件系统和首次刷机用的出厂镜像.
func (d Device) matchesType(kind string) bool {
	if d.imageType != "" && d.imageType != kind {
		return false
	}
	if strings.HasPrefix(d.target, "armsr/") {
		return kind == "combined-efi"
	}
	return kind == "sysupgrade" || kind == "sdcard"
}
