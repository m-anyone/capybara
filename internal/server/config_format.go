package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"unicode/utf8"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const (
	backupFormat   = "capybara"
	backupVersion  = 1
	maxBackupBytes = 4 << 20
)

// 导出字段独立于运行状态, 跨路由器迁移时只携带用户配置.
type backupConfig struct {
	Format   string         `json:"format"`
	Version  int            `json:"version"`
	Hostname string         `json:"hostname"`
	Timezone string         `json:"timezone"`
	Hosts    []openwrt.Host `json:"hosts"`
	App      store.Config   `json:"app"`
}

var (
	errInvalidBackup = errors.New("invalid configuration backup")
	// 兼容 OpenWrt 时区名中的空格, 下划线和 UTC 偏移. 应用前再匹配目标设备时区列表.
	backupZone = regexp.MustCompile(`^[A-Za-z0-9_+-]+([ /][A-Za-z0-9_+-]+)*$`)
)

// 每层对象都逐个消费规定的字段, 同时检查大小写, 未知键, 重复键和缺失键.
type backupObject map[string]any

func (fields backupObject) UnmarshalJSON(data []byte) error {
	if !decodeFields(json.NewDecoder(bytes.NewReader(data)), fields) {
		return errInvalidBackup
	}
	return nil
}

func parseBackup(data []byte) (backupConfig, error) {
	if len(data) > maxBackupBytes {
		return backupConfig{}, errInvalidBackup
	}
	return decodeBackup(data)
}

// 上传与旧版完整恢复快照共用格式校验. 后者的大小由存储层限制, 兼容重新编码后增大的 JSON.
func decodeBackup(data []byte) (backupConfig, error) {
	if !utf8.Valid(data) {
		return backupConfig{}, errInvalidBackup
	}
	var cfg backupConfig
	var hosts hostRecords
	var notes backupNotes
	var port *int // 旧版 v1 文件省略端口, 显式提供时必须是浏览器可访问的端口.
	fields := backupObject{
		"format": &cfg.Format, "version": &cfg.Version, "hostname": &cfg.Hostname,
		"timezone": &cfg.Timezone, "hosts": &hosts,
		"app": &backupObject{
			"sessionTTLSeconds": &cfg.App.SessionTTLSeconds, "maxSessions": &cfg.App.MaxSessions,
			"port":        &optionalField{target: &port},
			"deviceNotes": &notes, "rebootPlan": (*backupPlan)(&cfg.App.RebootPlan),
		},
	}
	if json.Unmarshal(data, &fields) != nil || cfg.Format != backupFormat || cfg.Version != backupVersion ||
		!validBackupSystem(cfg.Hostname, cfg.Timezone) {
		return backupConfig{}, errInvalidBackup
	}
	if port != nil {
		if !store.ValidPort(*port) {
			return backupConfig{}, errInvalidBackup
		}
		cfg.App.Port = *port
	}
	cfg.App.DeviceNotes = notes
	normalized, err := openwrt.NormalizeHosts(hosts)
	if err != nil || !cfg.App.Valid() {
		return backupConfig{}, errInvalidBackup
	}
	cfg.Hosts = normalized
	return cfg, nil
}

func validBackupSystem(hostname, timezone string) bool {
	return openwrt.ValidHostname(hostname) && len(timezone) <= 128 && backupZone.MatchString(timezone)
}

// 对备份和恢复记录使用相同的字段校验. 显式 false 有效, null 属于格式错误.
type backupPlan store.RebootPlan

func (p *backupPlan) UnmarshalJSON(data []byte) error {
	var enabled *bool
	fields := backupObject{"enabled": &enabled, "time": &p.Time, "days": (*backupDays)(&p.Days)}
	if json.Unmarshal(data, &fields) != nil || enabled == nil {
		return errInvalidBackup
	}
	p.Enabled = *enabled
	return nil
}

// 导入文件允许包含大量设备备注, 重启日期仍最多七项, 逐项读取可限制无效数组的内存占用.
type backupDays []int

func (days *backupDays) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return errInvalidBackup
	}
	for dec.More() {
		var day int
		if len(*days) >= 7 || dec.Decode(&day) != nil {
			return errInvalidBackup
		}
		*days = append(*days, day)
	}
	return nil
}

type backupNotes []store.DeviceNote

func (notes *backupNotes) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return errInvalidBackup
	}
	rows := backupNotes{}
	for dec.More() {
		var mac string
		var raw json.RawMessage
		if !decodeFields(dec, map[string]any{"mac": &mac, "note": &raw}) {
			return errInvalidBackup
		}
		mac = openwrt.DeviceMAC(mac)
		note, ok := parseDeviceNote(raw)
		if mac == "" || !ok || note == "" {
			return errInvalidBackup
		}
		// 统一 MAC 后由 Config.Valid 检查重复记录.
		rows = append(rows, store.DeviceNote{MAC: mac, Note: note})
	}
	*notes = rows
	return nil
}
