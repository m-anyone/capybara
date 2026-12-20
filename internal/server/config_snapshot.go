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
	Timezone   string           `json:"timezone"`
	Hosts      []openwrt.Host   `json:"hosts"`
	RebootPlan store.RebootPlan `json:"rebootPlan"`
}

func (cfg backupConfig) system() importSystem {
	return importSystem{
		Format: importSnapshotFormat, Hostname: cfg.Hostname, Timezone: cfg.Timezone,
		Hosts: cfg.Hosts, RebootPlan: cfg.App.RebootPlan,
	}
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
	}
	if json.Unmarshal(data, &fields) != nil {
		// 旧版恢复记录包含完整备份. 先按原格式校验全部字段, 再提取系统配置.
		cfg, err := decodeBackup(data)
		if err != nil {
			return importSystem{}, err
		}
		return cfg.system(), nil
	}
	if !utf8.Valid(data) || s.Format != importSnapshotFormat ||
		!validBackupSystem(s.Hostname, s.Timezone) || !s.RebootPlan.Valid() {
		return importSystem{}, errInvalidBackup
	}
	hosts, err := openwrt.NormalizeHosts(s.Hosts)
	if err != nil {
		return importSystem{}, errInvalidBackup
	}
	s.Hosts = hosts
	return s, nil
}
