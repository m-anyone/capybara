package backup

import (
	"io"

	"capybara/internal/openwrt"
)

// 在生成恢复文件头之前校验执行入口. 已有 root 任务表沿用 OpenWrt 读写上限.
func systemTask(r io.Reader, path string, size int64, newCrontab bool) ([]byte, error) {
	limit := int64(128 << 10)
	if path == openwrt.RootCrontabPath && !newCrontab {
		limit = openwrt.MaxCrontabBytes
	}
	if size > limit {
		return nil, ErrInvalid
	}
	data, err := io.ReadAll(r)
	if err != nil || int64(len(data)) != size {
		return nil, ErrInvalid
	}
	if path == openwrt.RootCrontabPath {
		// 目标清单缺少任务表时, 只接受一个规范受管段. 旧版计划在导入前加入重启保护.
		if newCrontab && !openwrt.ValidManagedCrontab(data) {
			return nil, ErrIncompatible
		}
		data, err = openwrt.UpgradeManagedCrontab(data)
		if err != nil || int64(len(data)) > limit {
			return nil, ErrInvalid
		}
	} else if !openwrt.ValidLimitAsset(path, data) && !openwrt.ValidAccessAsset(path, data) {
		return nil, ErrInvalid
	}
	return data, nil
}
