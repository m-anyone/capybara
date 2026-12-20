package server

import (
	"encoding/json"
	"unicode/utf8"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const importSnapshotFormat = "capybara-import-v1"

// 断电恢复只需核对四项系统配置. 设备备注, 会话设置和端口随最终 SQLite 事务提交.
type importSystem struct {
	Format     string           `json:"format"`
	Hostname   string           `json:"hostname"`
	Configured *string          `json:"configuredHostname,omitempty"`
	Timezone   string           `json:"timezone"`
	Hosts      []openwrt.Host   `json:"hosts"`
	RebootPlan store.RebootPlan `json:"rebootPlan"`
}

// 旧恢复记录和导入目标只有一个名称. 原值快照额外区分未设置的 UCI 选项和运行名称.
func (s importSystem) hostnameState() openwrt.HostnameState {
	names := openwrt.HostnameState{Hostname: s.Hostname, Configured: s.Hostname}
	if s.Configured != nil {
		names.Configured = *s.Configured
	}
	return names
}

func (cfg backupConfig) system() importSystem {
	return importSystem{
		Format: importSnapshotFormat, Hostname: cfg.Hostname, Timezone: cfg.Timezone,
		Hosts: cfg.Hosts, RebootPlan: cfg.App.RebootPlan,
	}
}

func (current configSnapshot) system() importSystem {
	s := current.backupConfig.system()
	// 两处同为合法设备名时沿用原有的单名称记录.
	if current.names.Hostname != current.names.Configured || !openwrt.ValidHostname(current.names.Hostname) {
		s.Hostname = current.names.Hostname
		s.Configured = &current.names.Configured
	}
	return s
}

func (s importSystem) snapshot() ([]byte, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	_, err = decodeImportSnapshot(data)
	return data, err
}

func decodeImportSnapshot(data []byte) (importSystem, error) {
	var s importSystem
	fields := backupObject{
		"format": &s.Format, "hostname": &s.Hostname, "timezone": &s.Timezone,
		"hosts": (*hostRecords)(&s.Hosts), "rebootPlan": (*backupPlan)(&s.RebootPlan),
		"configuredHostname": &optionalField{target: &s.Configured},
	}
	if json.Unmarshal(data, &fields) != nil {
		// 旧版恢复记录包含完整备份. 先按原格式校验全部字段, 再提取系统配置.
		cfg, err := decodeBackup(data)
		if err != nil {
			return importSystem{}, err
		}
		return cfg.system(), nil
	}
	// 原名可能是 LuCI 或 SSH 设置的旧值. 单名称的快照沿用备份文件的校验规则.
	if !utf8.Valid(data) || s.Format != importSnapshotFormat || !s.hostnameState().Valid() ||
		(s.Configured == nil && !openwrt.ValidHostname(s.Hostname)) || !validBackupTimezone(s.Timezone) || !s.RebootPlan.Valid() {
		return importSystem{}, errInvalidBackup
	}
	hosts, err := openwrt.NormalizeHosts(s.Hosts)
	if err != nil {
		return importSystem{}, errInvalidBackup
	}
	s.Hosts = hosts
	return s, nil
}
