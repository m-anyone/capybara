package store

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
)

// 每个 MAC 仅保存最后一次确认在线时的快照. 设备配置由 OpenWrt 提供.
const deviceHistorySchema = `
CREATE TABLE IF NOT EXISTS device_history (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  hostname TEXT NOT NULL,
  addresses TEXT NOT NULL,
  connection TEXT NOT NULL CHECK (connection IN ('wifi','wired','unknown')),
  interface TEXT NOT NULL,
  ssid TEXT NOT NULL,
  band TEXT NOT NULL,
  last_seen INTEGER NOT NULL CHECK (last_seen > 0)
) STRICT, WITHOUT ROWID;
`

type DeviceHistory struct {
	MAC        string
	Hostname   string
	Addresses  []string
	Connection string
	Interface  string
	SSID       string
	Band       string
	LastSeen   int64 // Unix 秒, 同时作为忘记设备时核对的版本.
}

var errDeviceHistory = errors.New("invalid device history")

// 连接历史和流量归档使用相同的小写单播地址.
func validDeviceMAC(mac string) bool {
	addr, err := net.ParseMAC(mac)
	return err == nil && len(addr) == 6 && addr[0]&1 == 0 && mac != "00:00:00:00:00:00" && addr.String() == mac
}

func (d DeviceHistory) valid() bool {
	if !validDeviceMAC(d.MAC) || d.LastSeen <= 0 {
		return false
	}
	// 设备地址来自内网快照, 使用空格分隔的纯 IPv4 和 IPv6 地址.
	for _, raw := range d.Addresses {
		if ip, err := netip.ParseAddr(raw); err != nil || ip.Zone() != "" {
			return false
		}
	}
	return true
}

// RecordDeviceHistory 在同一事务内保存整批设备. 仅接受更新的采样, 防止迟到的查询覆盖重连记录.
func (s *Store) RecordDeviceHistory(ctx context.Context, rows []DeviceHistory) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 无线关联可能早于 DHCP 续租. 保留最近一次识别到的名称和地址, 接口和频段始终跟随本次连接.
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO device_history
		(mac,hostname,addresses,connection,interface,ssid,band,last_seen) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(mac) DO UPDATE SET
		hostname=coalesce(nullif(excluded.hostname,''),device_history.hostname),
		addresses=coalesce(nullif(excluded.addresses,''),device_history.addresses),
		connection=excluded.connection, interface=excluded.interface, ssid=excluded.ssid,
		band=excluded.band, last_seen=excluded.last_seen WHERE excluded.last_seen > device_history.last_seen`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, d := range rows {
		if !d.valid() {
			return errDeviceHistory
		}
		if d.Connection == "" {
			d.Connection = "unknown"
		}
		if _, err := stmt.ExecContext(ctx, d.MAC, d.Hostname, strings.Join(d.Addresses, " "),
			d.Connection, d.Interface, d.SSID, d.Band, d.LastSeen); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeviceHistory(ctx context.Context) ([]DeviceHistory, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT mac,hostname,addresses,connection,interface,ssid,band,last_seen
		FROM device_history ORDER BY mac`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var history []DeviceHistory
	for rows.Next() {
		var d DeviceHistory
		var addresses string
		if err := rows.Scan(&d.MAC, &d.Hostname, &addresses, &d.Connection, &d.Interface, &d.SSID, &d.Band, &d.LastSeen); err != nil {
			return nil, err
		}
		d.Addresses = strings.Fields(addresses)
		if !d.valid() {
			return nil, errDeviceHistory
		}
		history = append(history, d)
	}
	return history, rows.Err()
}

// DeleteDeviceHistory 仅直接清理无待处理任务且最后在线时间仍匹配的设备.
func (s *Store) DeleteDeviceHistory(ctx context.Context, mac string, lastSeen int64) (bool, error) {
	if !validDeviceMAC(mac) || lastSeen <= 0 {
		return false, errDeviceHistory
	}
	return deviceChanged(s.db.ExecContext(ctx, `DELETE FROM device_history WHERE mac=?1 AND last_seen=?2
		AND NOT EXISTS(SELECT 1 FROM device_cleanups WHERE mac=?1)`, mac, lastSeen))
}
