package openwrt

import "context"

// 先核对 AP, 再按逻辑 WiFi 配置一次网段. 双频的两个接口使用同一个目标.
func (c *Client) prepareWiFiAccess(ctx context.Context, change *wifiChange, manager wifiNetworkManager) (wifiProvision, error) {
	change.Check = true
	check, err := c.writeWiFi(ctx, *change)
	change.Check = false
	if err != nil {
		return wifiProvision{}, err
	}
	if err := ctx.Err(); err != nil {
		return wifiProvision{}, err
	}
	// 已有独立网段的防火墙和无线配置分阶段提交. 新建和迁移仍按无线引用恢复网段.
	if change.Toggle != nil && check.Current != "" {
		return wifiProvision{Existing: &check}, nil
	}
	// 共享网段的公网状态来自 AP 所属网络. 在分配独立网段前核对该快照.
	if check.Current == "" && change.expectedAccess != nil &&
		*change.expectedAccess != (WiFiAccessSnapshot{Internet: check.Internet}) {
		return wifiProvision{}, ErrWiFiConflict
	}
	internet, lan, admin, limit := change.Internet, change.LAN, change.Admin, change.Limit
	if change.Add != nil {
		internet, lan, admin = change.Add.Internet, &change.Add.LAN, &change.Add.Admin
		limit = &change.Add.Limit
	}
	setup, err := manager.prepareWiFiNetwork(ctx, check.Current, internet, lan, admin, limit, change.expectedAccess)
	if err != nil {
		return wifiProvision{}, err
	}
	if !wifiManagedName.MatchString(setup.Name) || check.Current != "" && check.Current != setup.Name {
		if setup.Undo(context.WithoutCancel(ctx)) != nil {
			return wifiProvision{}, ErrWiFiRollback
		}
		c.finishWiFiJournal(ctx, setup.Journal)
		return wifiProvision{}, ErrWiFiConflict
	}
	change.Target, change.Current, change.Expect = setup.Name, check.Current, check.Before
	if change.Toggle != nil && change.LAN == nil {
		change.LAN = &check.LAN
	}
	if change.Toggle != nil && change.Admin == nil {
		change.Admin = &check.Admin
	}
	return setup, nil
}

// 持久化网段信息即可从 UCI 判断操作是否完成. 无线原文只参与进程内的并发检查.
func (c *Client) prepareWiFiDelete(ctx context.Context, change *wifiChange) (*wifiJournal, error) {
	change.Check = true
	check, err := c.writeWiFi(ctx, *change)
	change.Check = false
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	change.Current, change.Expect = check.Current, check.Before
	if check.Current == "" {
		return nil, nil
	}
	j := wifiJournal{Action: "delete", Name: check.Current, Zone: *check.Zone}
	if err := c.beginWiFiJournal(ctx, j); err != nil {
		return nil, err
	}
	return &j, nil
}
