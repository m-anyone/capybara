package openwrt

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
)

// /var/run 中的记录只描述本次开机期间的操作. 服务重启可以接续, 路由器重新开机由系统按自启设置启动 cron.
type timezoneChange struct {
	Before zoneSetting `json:"before"`
	After  zoneSetting `json:"after"`
	Import bool        `json:"import"`
}

type timezoneRecord struct {
	Change  *timezoneChange `json:"change"`
	Running bool            `json:"running"`
	Enabled bool            `json:"enabled"`
}

const maxTimezoneRecord = 16 << 10

func (c *Client) saveTimezoneRecord(r timezoneRecord) error {
	data, err := json.Marshal(r)
	if err != nil || len(data) > maxTimezoneRecord {
		return errResponse
	}
	// 私有临时文件同步后原子发布, 保留其它操作已写入的记录.
	return installManagedFile(c.timezoneRecoveryPath, string(data))
}

func (c *Client) timezoneRecord() (*timezoneRecord, error) {
	f, err := openConfigFile(c.timezoneRecoveryPath, true)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxTimezoneRecord+1))
	var r timezoneRecord
	if err != nil || len(raw) > maxTimezoneRecord || json.Unmarshal(raw, &r) != nil {
		return nil, errResponse
	}
	// 严格检查字段、格式和权限后才允许恢复操作.
	want, err := json.Marshal(r)
	if err != nil || !bytes.Equal(raw, want) || (r.Change == nil && !r.Running) {
		return nil, errResponse
	}
	return &r, nil
}

func (c *Client) finishTimezone() error {
	if err := os.Remove(c.timezoneRecoveryPath); err != nil {
		return ErrTimezonePending
	}
	return nil
}
