package store

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
)

// 每个 MAC 独立保存仍待清理的原始配置. 仅有配置的设备以 last_seen 为 0 标识.
const deviceCleanupSchema = `
CREATE TABLE IF NOT EXISTS device_cleanups (
  mac TEXT PRIMARY KEY CHECK (length(mac) = 17 AND mac = lower(mac)),
  last_seen INTEGER NOT NULL CHECK (last_seen >= 0),
  hostname TEXT NOT NULL,
  ip TEXT NOT NULL,
  upload INTEGER NOT NULL CHECK (upload >= 0),
  download INTEGER NOT NULL CHECK (download >= 0),
  proxy_revision TEXT NOT NULL DEFAULT ''
) STRICT, WITHOUT ROWID;
`

type DeviceCleanup struct {
	MAC           string
	LastSeen      int64
	Hostname      string
	IP            string
	Upload        int
	Download      int
	ProxyRevision string `json:",omitempty"`
}

var errDeviceCleanup = errors.New("invalid device cleanup")

func (c DeviceCleanup) valid() bool {
	if !validDeviceMAC(c.MAC) || c.LastSeen < 0 || c.Upload < 0 || c.Download < 0 {
		return false
	}
	if c.IP != "" {
		ip, err := netip.ParseAddr(c.IP)
		return err == nil && ip.Is4()
	}
	return true
}

func (s *Store) DeviceCleanups(ctx context.Context) ([]DeviceCleanup, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT mac,last_seen,hostname,ip,upload,download,proxy_revision FROM device_cleanups ORDER BY mac")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []DeviceCleanup
	for rows.Next() {
		var c DeviceCleanup
		if err := rows.Scan(&c.MAC, &c.LastSeen, &c.Hostname, &c.IP, &c.Upload, &c.Download, &c.ProxyRevision); err != nil {
			return nil, err
		}
		if !c.valid() {
			return nil, errDeviceCleanup
		}
		tasks = append(tasks, c)
	}
	return tasks, rows.Err()
}

func deviceChanged(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// 前两个参数始终为 MAC 和最后在线时间. 历史表的时间严格大于 0, 用 0 匹配缺失的历史.
const sameDeviceHistory = `coalesce((SELECT last_seen FROM device_history WHERE mac=?1),0)=?2`
const sameDeviceCleanup = `mac=?1 AND last_seen=?2 AND hostname=?3 AND ip=?4 AND upload=?5 AND download=?6 AND proxy_revision=?7`

// BeginDeviceCleanup 在首次修改系统配置前按 MAC 登记任务, 并在同一条语句内核对历史版本.
func (s *Store) BeginDeviceCleanup(ctx context.Context, c DeviceCleanup) (bool, error) {
	if !c.valid() {
		return false, errDeviceCleanup
	}
	return deviceChanged(s.db.ExecContext(ctx, `INSERT INTO device_cleanups(mac,last_seen,hostname,ip,upload,download,proxy_revision)
		SELECT ?1,?2,?3,?4,?5,?6,?7 WHERE `+sameDeviceHistory+` ON CONFLICT(mac) DO NOTHING`,
		c.MAC, c.LastSeen, c.Hostname, c.IP, c.Upload, c.Download, c.ProxyRevision))
}

// AdvanceDeviceCleanup 仅清空已核对的配置项. 重试时核对剩余原值和连接历史, 保护管理端的后续修改.
func (s *Store) AdvanceDeviceCleanup(ctx context.Context, before, after DeviceCleanup) (bool, error) {
	if !before.valid() || after.MAC != before.MAC || after.LastSeen != before.LastSeen ||
		after.Hostname != "" && after.Hostname != before.Hostname ||
		after.IP != "" && after.IP != before.IP ||
		after.Upload != 0 && after.Upload != before.Upload ||
		after.Download != 0 && after.Download != before.Download ||
		after.ProxyRevision != "" && after.ProxyRevision != before.ProxyRevision {
		return false, errDeviceCleanup
	}
	return deviceChanged(s.db.ExecContext(ctx, `UPDATE device_cleanups SET hostname=?8,ip=?9,upload=?10,download=?11,proxy_revision=?12
		WHERE `+sameDeviceCleanup+` AND `+sameDeviceHistory,
		before.MAC, before.LastSeen, before.Hostname, before.IP, before.Upload, before.Download, before.ProxyRevision,
		after.Hostname, after.IP, after.Upload, after.Download, after.ProxyRevision))
}

// FinishDeviceCleanup 成功时在同一事务里移除任务和原历史. 重连, 拉黑或配置冲突时仅取消匹配的任务.
func (s *Store) FinishDeviceCleanup(ctx context.Context, c DeviceCleanup, forget bool) (bool, error) {
	if !c.valid() {
		return false, errDeviceCleanup
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	ok, err := deviceChanged(tx.ExecContext(ctx, `DELETE FROM device_cleanups WHERE `+sameDeviceCleanup+`
		AND (?8=0 OR `+sameDeviceHistory+`)`, c.MAC, c.LastSeen, c.Hostname, c.IP, c.Upload, c.Download, c.ProxyRevision, forget))
	if err != nil || !ok {
		return false, err
	}
	if forget && c.LastSeen > 0 {
		ok, err = deviceChanged(tx.ExecContext(ctx, "DELETE FROM device_history WHERE mac=? AND last_seen=?", c.MAC, c.LastSeen))
		if err != nil || !ok {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
