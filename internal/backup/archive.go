// Package backup 校验 OpenWrt 系统配置归档, 以干净的 tar 头重新生成恢复文件.
package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"runtime"
	"strings"

	"capybara/internal/openwrt"
)

const MaxBytes = openwrt.MaxNativeBackupBytes

var (
	ErrInvalid      = errors.New("invalid OpenWrt configuration backup")
	ErrTooLarge     = errors.New("OpenWrt backup exceeds size limit")
	ErrIncompatible = errors.New("incompatible OpenWrt device or firmware")
)

// Prepare 在导出和导入时都使用当前设备的 sysupgrade -l 清单.
// 导入输出为原生 tar.gz, 仅使用本次校验通过的文件内容和权限.
func Prepare(data []byte, files []string, identity openwrt.FirmwareIdentity, exporting bool) ([]byte, Summary, error) {
	root := "/"
	// macOS 开发环境的 /etc 是指向 /private/etc 的系统链接.
	if runtime.GOOS == "darwin" {
		root = "/private"
	}
	return prepareAt(root, data, files, identity, exporting)
}

func prepareAt(root string, data []byte, files []string, identity openwrt.FirmwareIdentity, exporting bool) ([]byte, Summary, error) {
	if len(data) > MaxBytes {
		return nil, Summary{}, ErrTooLarge
	}
	src := bytes.NewReader(data)
	gz, err := gzip.NewReader(src)
	if err != nil {
		return nil, Summary{}, ErrInvalid
	}
	defer gz.Close()
	gz.Multistream(false)
	source, err := identify(gz.Comment, identity, exporting)
	if err != nil {
		return nil, Summary{}, err
	}
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	if exporting {
		zip.Comment = comment(source)
		if len(zip.Comment) > 511 {
			return nil, Summary{}, ErrInvalid
		}
	}
	// 直接限制 gzip 解压流, 文件头, 填充及隐藏的扩展记录都计入上限.
	raw := &io.LimitedReader{R: gz, N: MaxBytes + 1}
	dst := tar.NewWriter(zip)
	count, err := repack(raw, dst, root, files, exporting)
	if raw.N == 0 {
		return nil, Summary{}, ErrTooLarge
	}
	if err != nil {
		return nil, Summary{}, err
	}
	if src.Len() != 0 || dst.Close() != nil || zip.Close() != nil {
		return nil, Summary{}, ErrInvalid
	}
	if out.Len() > MaxBytes {
		return nil, Summary{}, ErrTooLarge
	}
	return out.Bytes(), Summary{FirmwareIdentity: source, Files: count}, nil
}

func repack(raw *io.LimitedReader, dst *tar.Writer, root string, files []string, exporting bool) (int, error) {
	allowed := make(map[string]bool, len(files))
	for _, file := range files {
		if name, ok := strings.CutPrefix(file, "/"); ok && validName(name) && !excluded(name) {
			allowed[name] = true
		}
	}
	reader := tar.NewReader(raw)
	seen := make(map[string]bool)
	var offset int64
	count := 0
	for {
		h, err := reader.Next()
		consumed := MaxBytes + 1 - raw.N
		if err == io.EOF {
			// 强制两个 tar 结束块, 继续读至 gzip 校验和, 尾部只允许完整的零填充块.
			if consumed != offset+1024 || !seen["etc/config/system"] {
				return 0, ErrInvalid
			}
			n, err := io.Copy(padding{}, raw)
			if err != nil || n%512 != 0 {
				return 0, ErrInvalid
			}
			return count, nil
		}
		// 每项恰好一个常规头. 拒绝扩展头, 稀疏文件, 链接和特殊权限.
		if err != nil || consumed != offset+512 || h.Typeflag != tar.TypeReg || h.Linkname != "" ||
			h.Uid != 0 || h.Gid != 0 || h.Mode&^0755 != 0 || h.Mode&0400 == 0 || !validName(h.Name) || seen[h.Name] {
			return 0, ErrInvalid
		}
		if h.Size > MaxBytes-consumed {
			return 0, ErrTooLarge
		}
		offset = consumed + (h.Size+511)/512*512
		seen[h.Name] = true
		if excluded(h.Name) {
			if !exporting {
				return 0, ErrInvalid
			}
			continue
		}
		path := "/" + h.Name
		newCrontab := !exporting && !allowed[h.Name] && path == openwrt.RootCrontabPath
		if !newCrontab && !allowed[h.Name] {
			if !exporting {
				return 0, ErrIncompatible
			}
			return 0, ErrInvalid
		}
		mode, err := targetMode(root, h.Name, h.Mode)
		if err != nil {
			return 0, err
		}
		header := &tar.Header{Name: h.Name, Mode: mode, Size: h.Size, ModTime: h.ModTime, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}
		if err := dst.WriteHeader(header); err != nil {
			return 0, ErrInvalid
		}
		if newCrontab || managedAsset(path) {
			// 新增的系统执行入口只接受内置脚本或受管计划, 限制特例到指定文件和内容.
			if h.Size > 128<<10 {
				return 0, ErrInvalid
			}
			data, err := io.ReadAll(reader)
			if err != nil || int64(len(data)) != h.Size {
				return 0, ErrInvalid
			}
			if newCrontab {
				if !openwrt.ValidManagedCrontab(data) {
					return 0, ErrIncompatible
				}
			} else if !openwrt.ValidLimitAsset(path, data) && !openwrt.ValidAccessAsset(path, data) {
				return 0, ErrInvalid
			}
			if _, err := dst.Write(data); err != nil {
				return 0, ErrInvalid
			}
		} else if _, err := io.CopyN(dst, reader, h.Size); err != nil {
			return 0, ErrInvalid
		}
		count++
	}
}

type padding struct{}

func (padding) Write(p []byte) (int, error) {
	if bytes.Count(p, []byte{0}) != len(p) {
		return 0, ErrInvalid
	}
	return len(p), nil
}
